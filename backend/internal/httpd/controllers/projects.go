// Package controllers holds the HTTP-facing controllers for the /api/v1
// surface. Each controller groups one resource's routes, exposes a Register
// method, and depends on service interfaces — never
// directly on stores, lifecycle reducers, or adapters.
package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
)

// ProjectsController owns the /projects routes. Paired policy confirmations
// also require the current conversation controller.
type ProjectsController struct {
	Mgr  projectsvc.Manager
	Chat ConversationService
}

// Register mounts the project routes on the supplied router.
func (c *ProjectsController) Register(r chi.Router) {
	r.Get("/projects", c.list)
	r.Get("/projects/archived", c.listArchived)
	r.Post("/projects/{id}/restore", c.restore)
	r.Post("/projects", c.add)
	r.Post("/projects/clone", c.clone)
	r.Post("/projects/clone/prepare", c.prepareClone)
	r.Post("/projects/clone/prepare/stream", c.prepareCloneStream)
	r.Post("/projects/clone/check", c.checkCloneDestination)
	r.Post("/projects/clone/cleanup", c.cleanupPreparedClone)
	r.Post("/projects/initialize", c.initialize)
	r.Get("/projects/{id}", c.get)
	r.Get("/projects/{id}/workspace-repos/candidates", c.workspaceRepoCandidates)
	r.Post("/projects/{id}/workspace-repos", c.addWorkspaceRepo)
	r.Put("/projects/{id}", c.updateSettings)
	r.Put("/projects/{id}/config", c.setConfig)
	r.Patch("/projects/{id}/permissions", c.setPermissions)
	r.Delete("/projects/{id}/permissions", c.forgetPermissions)
	r.Delete("/projects/{id}", c.remove)
}

type WorkspaceRepoCandidatesResponse struct {
	Names []string `json:"names"`
}

type AddWorkspaceRepoInput struct {
	Name string `json:"name" minLength:"1" description:"Direct child folder name in this workspace."`
}

func (c *ProjectsController) workspaceRepoCandidates(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/projects/{id}/workspace-repos/candidates")
		return
	}
	names, err := c.Mgr.WorkspaceRepoCandidates(r.Context(), projectID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, WorkspaceRepoCandidatesResponse{Names: names})
}

func (c *ProjectsController) addWorkspaceRepo(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/{id}/workspace-repos")
		return
	}
	var in AddWorkspaceRepoInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	p, err := c.Mgr.AddWorkspaceRepo(r.Context(), projectID(r), in.Name)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ProjectResponse{Project: p})
}

func (c *ProjectsController) checkCloneDestination(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/clone/check")
		return
	}
	var in projectsvc.CloneInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	result, err := c.Mgr.CheckCloneDestination(r.Context(), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}

func (c *ProjectsController) prepareClone(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/clone/prepare")
		return
	}
	var in projectsvc.CloneInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	result, err := c.Mgr.PrepareClone(r.Context(), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}

// prepareCloneStream runs the same clone as prepareClone and reports each git
// step as a server-sent event while it runs, so a long clone can show what it
// is doing. The final event carries the result or the error envelope.
func (c *ProjectsController) prepareCloneStream(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/clone/prepare/stream")
		return
	}
	var in projectsvc.CloneInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "SSE_UNSUPPORTED", "Streaming is not supported by this server", nil)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Progress is reported from git's stderr reader; the lock keeps a late
	// report from interleaving with, or following, the final event.
	var mu sync.Mutex
	done := false
	send := func(event ClonePrepareStreamEvent, final bool) {
		mu.Lock()
		defer mu.Unlock()
		if done {
			return
		}
		done = final
		data, err := json.Marshal(event)
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		flusher.Flush()
	}
	result, err := c.Mgr.PrepareCloneWithProgress(r.Context(), in, func(progress projectsvc.CloneProgress) {
		send(ClonePrepareStreamEvent{Progress: &progress}, false)
	})
	if err != nil {
		apiErr := envelope.StreamError(r, err)
		send(ClonePrepareStreamEvent{Error: &apiErr}, true)
		return
	}
	send(ClonePrepareStreamEvent{Result: &result}, true)
}

func (c *ProjectsController) cleanupPreparedClone(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/clone/cleanup")
		return
	}
	var in projectsvc.ClonePreparationCleanupInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if err := c.Mgr.CleanupPreparedClone(r.Context(), in); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (c *ProjectsController) clone(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/clone")
		return
	}
	var in projectsvc.CloneInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	p, err := c.Mgr.Clone(r.Context(), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusCreated, ProjectResponse{Project: p})
}

func (c *ProjectsController) list(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/projects")
		return
	}
	projects, err := c.Mgr.List(r.Context())
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	if projects == nil {
		projects = []projectsvc.Summary{}
	}
	envelope.WriteJSON(w, http.StatusOK, ListProjectsResponse{Projects: projects})
}

func (c *ProjectsController) add(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects")
		return
	}
	var in projectsvc.AddInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	p, err := c.Mgr.Add(r.Context(), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusCreated, ProjectResponse{Project: p})
}

func (c *ProjectsController) initialize(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/initialize")
		return
	}
	var in projectsvc.InitializeRepositoryInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	result, err := c.Mgr.InitializeRepository(r.Context(), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}
func (c *ProjectsController) get(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/projects/{id}")
		return
	}
	got, err := c.Mgr.Get(r.Context(), projectID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	resp, err := newGetProjectResponse(got)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "INTERNAL_ERROR", "Internal server error", nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, resp)
}

func (c *ProjectsController) updateSettings(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "PUT", "/api/v1/projects/{id}")
		return
	}
	var in projectsvc.UpdateSettingsInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	p, err := c.Mgr.UpdateSettings(r.Context(), projectID(r), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ProjectResponse{Project: p})
}

func (c *ProjectsController) setConfig(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "PUT", "/api/v1/projects/{id}/config")
		return
	}
	var in projectsvc.SetConfigInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	p, err := c.Mgr.SetConfig(r.Context(), projectID(r), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ProjectResponse{Project: p})
}

func (c *ProjectsController) remove(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "DELETE", "/api/v1/projects/{id}")
		return
	}
	result, err := c.Mgr.Remove(r.Context(), projectID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, result)
}

func projectID(r *http.Request) domain.ProjectID {
	return domain.ProjectID(chi.URLParam(r, "id"))
}

func decodeJSON(r *http.Request, out any) error {
	return json.NewDecoder(r.Body).Decode(out)
}

// decodeJSONStrict rejects request bodies that include keys outside the target
// type. It is used where misspelled or retired fields must surface as a 400
// instead of being silently dropped.
func decodeJSONStrict(r *http.Request, out any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func (c *ProjectsController) setPermissions(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "PATCH", "/api/v1/projects/{id}/permissions")
		return
	}
	var in projectsvc.SetPermissionsInput
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	c.changePermissions(w, r, &in)
}

func (c *ProjectsController) forgetPermissions(w http.ResponseWriter, r *http.Request) {
	if c.Mgr == nil {
		apispec.NotImplemented(w, r, "DELETE", "/api/v1/projects/{id}/permissions")
		return
	}
	c.changePermissions(w, r, nil)
}

var reviewedPolicy = regexp.MustCompile(`^([A-Za-z0-9_-][A-Za-z0-9_.-]{0,127}):([a-f0-9]{64}):([a-f0-9]{64})$`)

func (c *ProjectsController) changePermissions(w http.ResponseWriter, r *http.Request, in *projectsvc.SetPermissionsInput) {
	ctx, id := r.Context(), projectID(r)
	headers := r.Header.Values("X-AO-Project-Policy")
	if !launchOperator(r) || len(headers) != 0 && !pairedDevice(ctx) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "PROJECT_PERMISSIONS_CONTROL", "Use an operator connection", nil)
		return
	}
	var p projectsvc.Project
	update := func(expected string) error {
		var err error
		if in == nil {
			p, err = c.Mgr.ForgetPermissions(ctx, id, expected)
		} else {
			p, err = c.Mgr.SetPermissions(ctx, id, *in, expected)
		}
		return err
	}
	var err error
	if len(headers) == 0 {
		// Existing Desktop callers explicitly choose a project default.
		err = update("")
	} else {
		parts := reviewedPolicy.FindStringSubmatch(headers[0])
		if len(headers) != 1 || parts == nil {
			envelope.WriteAPIError(w, r, 400, "validation", "PROJECT_PERMISSIONS_INVALID", "Invalid project policy confirmation", nil)
			return
		}
		svc, ok := c.Chat.(interface {
			WithProjectPolicy(context.Context, domain.SessionID, func(chatsvc.ApprovalPolicy) error) error
		})
		if !ok {
			apispec.NotImplemented(w, r, r.Method, r.URL.Path)
			return
		}
		err = svc.WithProjectPolicy(ctx, domain.SessionID(parts[1]), func(view chatsvc.ApprovalPolicy) error {
			if view.Revision != parts[2] || view.Project == nil || view.Project.ProjectID != string(id) || view.Project.Revision != parts[3] ||
				in != nil && (view.Harness != in.SourceHarness || view.Mode != in.Permissions) {
				return chatsvc.ErrApprovalChanged
			}
			return update(parts[3])
		})
		if err != nil {
			if _, ok := err.(*apierr.Error); !ok {
				err = apierr.Conflict("PROJECT_PERMISSIONS_CHANGED", "Review the current chat and project permissions", nil)
			}
		}
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ProjectResponse{Project: p})
}

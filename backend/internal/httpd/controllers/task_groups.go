package controllers

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/go-chi/chi/v5"
)

type TaskGroupStore interface {
	SetTaskGroupLimit(context.Context, domain.ProjectID, domain.TaskGroupRef, *int64) error
	ResumeTaskGroup(context.Context, domain.ProjectID, domain.TaskGroupRef) error
	PreviewTaskGroup(context.Context, domain.ProjectID, string, domain.SessionID) (domain.TaskGroupPreview, error)
	TaskGroupCosts(context.Context, domain.ProjectID, string) ([]domain.TaskGroupCost, error)
	ListTaskGroups(context.Context, domain.ProjectID) ([]domain.TaskGroup, error)
	CreateTaskGroup(context.Context, domain.ProjectID, string, string) (domain.TaskGroup, error)
	RenameTaskGroup(context.Context, domain.ProjectID, domain.TaskGroupRef, string) (domain.TaskGroup, error)
	DeleteTaskGroup(context.Context, domain.ProjectID, domain.TaskGroupRef) error
	SetTaskGroup(context.Context, domain.ProjectID, domain.SessionID, int64, domain.TaskGroupRef) error
}

func groupReply(w http.ResponseWriter, r *http.Request, out any, err error) {
	if err == nil {
		envelope.WriteJSON(w, http.StatusOK, out)
		return
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		err = apierr.NotFound("TASK_GROUP_TARGET_MISSING", "Project, task or group not found")
	case errors.Is(err, domain.ErrTaskGroupBudget):
		err = apierr.Conflict("TASK_GROUP_BUDGET", err.Error(), nil)
	case errors.Is(err, domain.ErrTaskGroupConflict):
		err = apierr.Conflict("TASK_GROUP_CHANGED", domain.ErrTaskGroupConflict.Error(), nil)
	case errors.Is(err, domain.ErrTaskGroupInUse):
		err = apierr.Conflict("TASK_GROUP_IN_USE", domain.ErrTaskGroupInUse.Error(), nil)
	case errors.Is(err, domain.ErrTaskGroupName):
		err = apierr.Invalid("INVALID_TASK_GROUP_NAME", domain.ErrTaskGroupName.Error(), nil)
	}
	envelope.WriteError(w, r, err)
}

func invalidGroupRequest(w http.ResponseWriter, r *http.Request) {
	envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_GROUP", "Invalid task group request", nil))
}

func (c *SessionsController) groups(w http.ResponseWriter, r *http.Request) {
	if c.TaskGroups == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	ctx, p, id := r.Context(), domain.ProjectID(chi.URLParam(r, "projectId")), chi.URLParam(r, "groupId")
	switch r.Method {
	case http.MethodGet:
		groups, err := c.TaskGroups.ListTaskGroups(ctx, p)
		groupReply(w, r, TaskGroupsResponse{Groups: groups}, err)
	case http.MethodPost:
		var in CreateTaskGroupRequest
		if decodeJSONStrict(r, &in) != nil || in.ClientRequestID == "" || !validClientRequestID(in.ClientRequestID) {
			invalidGroupRequest(w, r)
			return
		}
		group, err := c.TaskGroups.CreateTaskGroup(ctx, p, in.Name, in.ClientRequestID)
		groupReply(w, r, group, err)
	case http.MethodPut:
		var in RenameTaskGroupRequest
		if decodeJSONStrict(r, &in) != nil || in.Revision < 1 {
			invalidGroupRequest(w, r)
			return
		}
		group, err := c.TaskGroups.RenameTaskGroup(ctx, p, domain.TaskGroupRef{ID: id, Revision: in.Revision}, in.Name)
		groupReply(w, r, group, err)
	case http.MethodDelete:
		revision, err := strconv.ParseInt(r.URL.Query().Get("revision"), 10, 64)
		if err != nil || revision < 1 {
			invalidGroupRequest(w, r)
			return
		}
		err = c.TaskGroups.DeleteTaskGroup(ctx, p, domain.TaskGroupRef{ID: id, Revision: revision})
		groupReply(w, r, TaskGroupActionResponse{OK: true}, err)
	}
}

func (c *SessionsController) membership(w http.ResponseWriter, r *http.Request) {
	if c.TaskGroups == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	var in SetTaskGroupRequest
	if decodeJSONStrict(r, &in) != nil || in.Group == nil || in.Revision == nil || *in.Revision < 0 {
		invalidGroupRequest(w, r)
		return
	}
	err := c.TaskGroups.SetTaskGroup(r.Context(), domain.ProjectID(chi.URLParam(r, "projectId")), sessionID(r), *in.Revision, *in.Group)
	groupReply(w, r, TaskGroupActionResponse{OK: true}, err)
}

func (c *SessionsController) groupCosts(w http.ResponseWriter, r *http.Request) {
	if c.TaskGroups == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	p := domain.ProjectID(chi.URLParam(r, "projectId"))
	groups, err := c.TaskGroups.TaskGroupCosts(r.Context(), p, chi.URLParam(r, "groupId"))
	groupReply(w, r, TaskGroupCostsResponse{ProjectID: p, Groups: groups}, err)
}

func (c *SessionsController) groupBudget(w http.ResponseWriter, r *http.Request) {
	if c.TaskGroups == nil {
		apispec.NotImplemented(w, r, r.Method, r.URL.Path)
		return
	}
	ctx, p, id := r.Context(), domain.ProjectID(chi.URLParam(r, "projectId")), chi.URLParam(r, "groupId")
	if r.Method == http.MethodGet {
		preview, err := c.TaskGroups.PreviewTaskGroup(ctx, p, id, sessionID(r))
		groupReply(w, r, preview, err)
		return
	}
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		envelope.WriteAPIError(w, r, http.StatusForbidden, "forbidden", "HUMAN_REQUIRED", "A person must change the group budget or allow resumption", nil)
		return
	}
	var err error
	if r.Method == http.MethodPut {
		var raw struct {
			Revision   int64           `json:"revision"`
			MaxCostUSD json.RawMessage `json:"maxCostUsd"`
		}
		var in SetGroupLimitRequest
		if decodeJSONStrict(r, &raw) != nil || raw.Revision < 1 || json.Unmarshal(raw.MaxCostUSD, &in.MaxCostUSD) != nil || domain.ValidateMaxCost(in.MaxCostUSD) != nil {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_COST_LIMIT", "Enter a whole USD amount or null for unlimited and the current revision", nil))
			return
		}
		err = c.TaskGroups.SetTaskGroupLimit(ctx, p, domain.TaskGroupRef{ID: id, Revision: raw.Revision}, in.MaxCostUSD)
	} else {
		var in ResumeGroupRequest
		if decodeJSONStrict(r, &in) != nil || in.Revision < 1 {
			invalidGroupRequest(w, r)
			return
		}
		err = c.TaskGroups.ResumeTaskGroup(ctx, p, domain.TaskGroupRef{ID: id, Revision: in.Revision})
	}
	groupReply(w, r, TaskGroupActionResponse{OK: true}, err)
}

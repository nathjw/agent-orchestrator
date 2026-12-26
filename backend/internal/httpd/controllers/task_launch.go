package controllers

import (
	"context"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/go-chi/chi/v5"
)

type TaskLaunchQuery struct {
	Worker domain.AgentHarness `query:"worker,omitempty"`
}
type TaskLaunchResponse struct {
	ChatHarnesses []domain.AgentHarness             `json:"chatHarnesses"`
	Defaults      sessionmanager.TaskLaunchDefaults `json:"defaults"`
	Outputs       []domain.RequestedOutput          `json:"outputs"`
}
type TaskReceiptParam struct {
	ClientRequestID string `path:"clientRequestId"`
}
type TaskReceiptResponse struct {
	ProjectID       domain.ProjectID `json:"projectId"`
	ClientRequestID string           `json:"clientRequestId"`
	SessionID       domain.SessionID `json:"sessionId" description:"Empty if no task has been recorded for this request."`
}
type taskLaunchService interface {
	TaskLaunchDefaults(context.Context, domain.ProjectID, domain.AgentHarness) (sessionmanager.TaskLaunchDefaults, error)
	TaskReceipt(context.Context, domain.ProjectID, string) (domain.SessionID, error)
}

func (c *SessionsController) taskLaunch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if caller.HasAgentScope(ctx) || caller.From(ctx) != "" || r.Header.Get(caller.Header) != "" {
		envelope.WriteAPIError(w, r, 403, "forbidden", "TASK_LAUNCH_CONTROL", "Use an operator connection", nil)
		return
	}
	svc, ok := c.Svc.(taskLaunchService)
	if !ok {
		apispec.NotImplemented(w, r, "GET", r.URL.Path)
		return
	}
	project := queueProject(r)
	if id := chi.URLParam(r, "clientRequestId"); id != "" {
		if !validClientRequestID(id) {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_CLIENT_REQUEST_ID", "Invalid creation ID", nil))
			return
		}
		session, err := svc.TaskReceipt(ctx, project, id)
		if err != nil {
			envelope.WriteError(w, r, err)
			return
		}
		envelope.WriteJSON(w, 200, TaskReceiptResponse{ProjectID: project, ClientRequestID: id, SessionID: session})
		return
	}
	defaults, err := svc.TaskLaunchDefaults(ctx, project, domain.AgentHarness(r.URL.Query().Get("worker")))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	chat := []domain.AgentHarness{}
	if c.MemorySettings != nil {
		chat = append(chat, c.MemorySettings.ChatHarnesses(domain.AllHarnesses)...)
	}
	envelope.WriteJSON(w, 200, TaskLaunchResponse{ChatHarnesses: chat, Defaults: defaults, Outputs: []domain.RequestedOutput{"plan", "exploration", domain.RequestedOutputArtifact, "work_proposals"}})
}

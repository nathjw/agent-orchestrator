package controllers

import (
	"context"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

type taskAgentsService interface {
	TaskAgents(context.Context, domain.SessionID) ([]domain.Session, error)
	ManageTaskAgent(context.Context, domain.SessionID, string, string) (domain.Session, error)
	TaskAgentTerminalHistory(context.Context, domain.SessionID) (string, error)
}

func (c *SessionsController) taskAgents(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(taskAgentsService)
	if !ok {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/task-agents")
		return
	}
	agents, err := svc.TaskAgents(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	out := TaskAgentsResponse{Agents: make([]SessionView, 0, len(agents))}
	for _, agent := range agents {
		out.Agents = append(out.Agents, sessionView(r, agent))
	}
	envelope.WriteJSON(w, http.StatusOK, out)
}
func (c *SessionsController) manageTaskAgent(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(taskAgentsService)
	if !ok {
		apispec.NotImplemented(w, r, http.MethodPatch, "/api/v1/sessions/{sessionId}/task-agent")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in TaskAgentActionRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_JSON", "Invalid task agent action", nil)
		return
	}
	switch in.Action {
	case "lock", "unlock", "archive", "restore", "rename":
	default:
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_TASK_AGENT_ACTION", "Choose lock, unlock, archive, restore or rename", nil)
		return
	}
	agent, err := svc.ManageTaskAgent(r.Context(), sessionID(r), in.Action, in.Name)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, agent)})
}
func (c *SessionsController) taskAgentTerminalHistory(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(taskAgentsService)
	if !ok {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/task-agent/terminal-history")
		return
	}
	output, err := svc.TaskAgentTerminalHistory(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskAgentTerminalHistoryResponse{Output: output})
}

package controllers

import (
	"context"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
)

// StopAgentsRequest selects agents on this daemon only.
type StopAgentsRequest = sessionsvc.StopAgentsRequest

// StopAgentsResponse retains each agent's stop result, including partial failures.
type StopAgentsResponse = sessionsvc.StopAgentsResult

func (c *SessionsController) stopAgents(w http.ResponseWriter, r *http.Request) {
	r, valid := reviewedAgent(w, r)
	if !valid {
		return
	}
	service, ok := c.Svc.(interface {
		StopAgents(context.Context, sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error)
	})
	if !ok {
		envelope.WriteError(w, r, apierr.NotImplemented("AGENT_STOP_UNSUPPORTED", "This daemon cannot stop groups of agents"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in StopAgentsRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_JSON", "Invalid stop request", nil))
		return
	}
	out, err := service.StopAgents(r.Context(), in)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, out)
}

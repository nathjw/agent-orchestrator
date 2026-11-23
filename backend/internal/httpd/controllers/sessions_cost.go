package controllers

import (
	"context"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

func (c *SessionsController) sessionCost(w http.ResponseWriter, r *http.Request) {
	reader, ok := c.Svc.(interface {
		SessionCost(context.Context, domain.SessionID) (domain.SessionCost, error)
	})
	if !ok {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/cost")
		return
	}
	cost, err := reader.SessionCost(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionCostResponse(cost))
}

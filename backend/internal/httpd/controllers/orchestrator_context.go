package controllers

import (
	"context"
	"net/http"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
)

func (c *SessionsController) remindOrchestrator(w http.ResponseWriter, r *http.Request) {
	service, ok := c.Svc.(interface {
		RemindOrchestrator(context.Context, domain.SessionID) error
	})
	if !ok {
		envelope.WriteError(w, r, apierr.NotImplemented("ORCHESTRATOR_REMIND_UNSUPPORTED", "This daemon cannot remind orchestrators"))
		return
	}
	if err := service.RemindOrchestrator(r.Context(), orchestratorID(r)); err != nil {
		envelope.WriteErrorWithCode(w, r, err, "ORCHESTRATOR_REMIND_FAILED", "Could not remind orchestrator")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

package session

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

// RemindOrchestrator delivers current standing instructions through the normal
// session message path. Busy Chat sessions queue it until their current turn ends.
func (s *Service) RemindOrchestrator(ctx context.Context, id domain.SessionID) error {
	builder, ok := s.manager.(interface {
		OrchestratorInstructions(context.Context, domain.SessionID) (string, error)
	})
	if !ok {
		return apierr.NotImplemented("ORCHESTRATOR_REMIND_UNSUPPORTED", "This daemon cannot remind orchestrators")
	}
	prompt, err := builder.OrchestratorInstructions(ctx, id)
	if errors.Is(err, sessionmanager.ErrNotOrchestrator) {
		return apierr.Invalid("NOT_ORCHESTRATOR", err.Error(), nil)
	}
	if err != nil {
		return toAPIError(err)
	}
	return s.Send(ctx, id, "Orchestrator instruction reminder requested by the user. Reapply these current standing instructions while continuing the existing conversation and respecting the user's latest task and restrictions.\n\n"+prompt, nil)
}

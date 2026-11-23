package session

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// SessionCost delegates a read-only provider capability without widening the
// lifecycle command interface or starting an agent to answer a pricing query.
func (s *Service) SessionCost(ctx context.Context, id domain.SessionID) (domain.SessionCost, error) {
	reader, ok := s.manager.(interface {
		SessionCost(context.Context, domain.SessionID) (domain.SessionCost, error)
	})
	if !ok {
		return domain.SessionCost{}, nil
	}
	cost, err := reader.SessionCost(ctx, id)
	return cost, toAPIError(err)
}

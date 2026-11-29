package lifecycle

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// The production store provides the task-wide boundary. Small reducer fakes
// remain usable without duplicating the storage/concurrency implementation.
func (m *Manager) acquireTaskMutation(ctx context.Context, id domain.SessionID) (context.Context, func(), error) {
	if store, ok := m.store.(interface {
		AcquireTaskMutation(context.Context, domain.SessionID) (context.Context, func(), error)
	}); ok {
		return store.AcquireTaskMutation(ctx, id)
	}
	return ctx, func() {}, nil
}

func (m *Manager) acquireActivityMutation(ctx context.Context, id domain.SessionID, signal ports.ActivitySignal) (context.Context, func(), error) {
	if store, ok := m.store.(interface {
		AcquireTaskObservation(context.Context, domain.SessionID, string, string) (context.Context, func(), error)
	}); ok {
		return store.AcquireTaskObservation(ctx, id, signal.LaunchID, signal.ControllerGeneration)
	}
	return m.acquireTaskMutation(ctx, id)
}

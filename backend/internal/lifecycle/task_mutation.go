package lifecycle

import (
	"context"
	"errors"
	"time"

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

// Runtime observations are disposable: a busy task is probed again next tick.
// Each reducer checks the observed launch and current revision under admission;
// releasing between usage finalization and projection cannot update a new launch.
func (m *Manager) mutateRuntimeObservation(ctx context.Context, id domain.SessionID, fn func(domain.SessionRecord, time.Time) (domain.SessionRecord, bool)) error {
	acquire := m.acquireTaskMutation
	if store, ok := m.store.(interface {
		TryAcquireTaskMutation(context.Context, domain.SessionID) (context.Context, func(), error)
	}); ok {
		acquire = store.TryAcquireTaskMutation
	}
	err := m.mutateWithAdmission(ctx, id, acquire, fn)
	if errors.Is(err, domain.ErrTaskOperationActive) {
		return nil
	}
	return err
}

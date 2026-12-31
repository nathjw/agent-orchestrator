package automation

import (
	"context"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type stopStore interface {
	invocationStore
	FinishAutomationStop(context.Context, domain.AutomationRun, string, time.Time) error
}

// stopAttempt is shared by the operator request and startup/tick recovery.
// The kill return value describes freed capacity. Only a drained launch and
// durable termination of the same owner can release the single-flight gate.
func (s *Service) stopAttempt(ctx context.Context, selected domain.AutomationRun) error {
	if _, busy := s.stopping.LoadOrStore(selected.ID, struct{}{}); busy {
		return nil
	}
	defer s.stopping.Delete(selected.ID)
	st, ok := s.store.(stopStore)
	if !ok {
		return errors.New("automation stop storage unavailable")
	}
	run, found, err := st.GetAutomationRun(ctx, selected.ID)
	if err != nil || !found || !run.StopRequested || run.AttemptCount != selected.AttemptCount ||
		(run.Status != domain.AutomationRunRunning && run.Status != domain.AutomationRunSpawning) {
		return err
	}
	uncertain := func(message string) error {
		return st.FinishAutomationStop(context.WithoutCancel(ctx), run, message, s.clock().UTC())
	}
	// Stop intent already fences any new reservation. Let an existing
	// synchronous launch finish publishing (or rolling back) its runtime
	// before reading and stopping the final owner.
	if done, launching := s.projectLaunches.Load(run.ID); launching {
		select {
		case <-done.(chan struct{}):
		case <-ctx.Done():
			return uncertain("Waiting for project launch to finish")
		}
	}
	owner, found, err := st.GetSessionByAutomationRunID(ctx, run.ID)
	if err != nil || !found || run.SessionID == nil || owner.ID != *run.SessionID ||
		owner.AutomationRunID == nil || *owner.AutomationRunID != run.ID ||
		run.Restricted() && !ownsRun(owner, run) || s.spawner == nil {
		return uncertain("Cannot verify the selected session owner")
	}
	if !owner.IsTerminated {
		if _, err = s.spawner.Kill(ctx, owner.ID); err != nil {
			return uncertain("Session stop could not be confirmed")
		}
	}
	stopped, found, err := st.GetSession(ctx, owner.ID)
	if err != nil || !found || stopped.ID != owner.ID || stopped.AutomationRunID == nil || *stopped.AutomationRunID != run.ID ||
		!stopped.IsTerminated || s.spawner.LaunchInFlight(owner.ID) {
		return uncertain("Waiting for confirmed session termination")
	}
	if run.Restricted() {
		// Preserve any captured answer, recover interrupted turns and reclaim
		// the private workspace before publishing a terminal outcome.
		return s.reconcileInvocation(ctx, st, run, s.clock().UTC(), nil)
	}
	return st.FinishAutomationStop(ctx, run, "", s.clock().UTC())
}

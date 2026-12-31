package automation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type invocationStore interface {
	schedulerStore
	GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
	CaptureAutomationTurn(context.Context, domain.AutomationTurn) error
	RecordAutomationStage(context.Context, domain.AutomationRun, string, string, domain.AutomationRunStatus, time.Time) error
	RecoverInvocationClaim(context.Context, domain.AutomationRun, time.Time) error
}

type invocationOwner interface {
	SessionSpawner
	SpawnAutomationWorker(context.Context, ports.SpawnConfig) (domain.Session, int, int, error)
	PendingAutomationTurn(context.Context, domain.SessionID, domain.AutomationRunID) (*domain.AutomationTurn, error)
	ReclaimAutomation(context.Context, domain.SessionID, domain.AutomationRunID) error
}

func (s *Service) dispatchInvocation(ctx context.Context, store invocationStore, v domain.AutomationVersion, run domain.AutomationRun, now time.Time) error {
	var launchErr error
	owner, ok := s.spawner.(invocationOwner)
	if !ok || !v.AutomationWorker || !domain.RestrictedAutomation(v.Target) || v.ProjectID != run.WorktreeProjectID || (v.Target == domain.AutomationStandalone) != run.Standalone {
		launchErr = errors.New("isolated automation Chat unavailable")
	} else if err := s.validateProfile(ctx, domain.Automation{Target: v.Target, ProjectID: v.ProjectID, Kind: v.Kind, Harness: v.Harness, AccountID: v.AccountID, Model: v.Model, Mode: v.Mode, Effort: v.Effort}); err != nil {
		launchErr = err
	} else {
		session, _, _, err := owner.SpawnAutomationWorker(ctx, WorkerConfig(v, run))
		launchErr = err
		if err == nil {
			if !session.AutomationLaunchCompleted || session.ProvisionState.WithDefault() != domain.SessionProvisionReady {
				return nil
			}
			if !ownsRun(session.SessionRecord, run) {
				return store.RecordAutomationStage(ctx, run, "ownership", "Unverified session owner", "", now)
			}
			_, err = store.MarkAutomationRunRunning(context.WithoutCancel(ctx), run.ID, session.ID, now)
			return err
		}
	}
	if failedAt := s.clock().UTC(); failedAt.After(now) {
		now = failedAt
	}
	return errors.Join(launchErr, s.reconcileInvocation(context.WithoutCancel(ctx), store, run, now, launchErr))
}

func ownsRun(rec domain.SessionRecord, run domain.AutomationRun) bool {
	return rec.AutomationWorker && rec.ID != "" && rec.ProjectID == run.WorktreeProjectID && rec.Mode == domain.SessionModeChat &&
		rec.Kind == domain.KindWorker && rec.TaskParentID == "" && rec.Metadata.RuntimeHandleID == "" &&
		rec.Metadata.RuntimeLaunchID == "" && rec.Metadata.ProviderConversationID == "" &&
		rec.AutomationRunID != nil && *rec.AutomationRunID == run.ID && (run.SessionID == nil || *run.SessionID == rec.ID)
}

// A live registered launch owns the invocation, even past lease expiry. The
// one-shot driver cannot outlive its daemon or return with a running provider.
// After it drains, only its durable turn receipt is evidence of success.
func (s *Service) reconcileInvocation(ctx context.Context, store invocationStore, run domain.AutomationRun, now time.Time, launchErr error) error {
	block := func(stage string, cause error) error {
		return errors.Join(cause, store.RecordAutomationStage(ctx, run, stage, runError(cause), "", now))
	}
	session, found, err := store.GetSessionByAutomationRunID(ctx, run.ID)
	if err != nil {
		return block("ownership", err)
	}
	expired := run.LeaseExpiresAt != nil && !run.LeaseExpiresAt.After(now)
	if !found {
		if run.SessionID != nil || run.TurnResult != "" || len(run.Repositories) > 0 || run.Status == domain.AutomationRunRunning {
			return block("ownership", errors.New("Linked worker is missing"))
		}
		if launchErr != nil {
			return store.RecordAutomationStage(ctx, run, "spawn", runError(launchErr), domain.AutomationRunFailed, now)
		}
		if expired {
			return store.RecoverInvocationClaim(ctx, run, now)
		}
		return nil
	}
	owner, ok := s.spawner.(invocationOwner)
	if !ok || !ownsRun(session, run) {
		return block("ownership", errors.New("Cannot confirm automation worker ownership"))
	}
	if owner.LaunchInFlight(session.ID) {
		return nil
	}
	// Reload both sides after dropping the live launch check. An async turn
	// can finish between the active scan and the registry read.
	current, found, err := store.GetAutomationRun(ctx, run.ID)
	if err != nil {
		return block("ownership", err)
	}
	if !found || current.AttemptCount != run.AttemptCount || current.Status != domain.AutomationRunRunning && current.Status != domain.AutomationRunSpawning {
		return nil
	}
	if current.StopRequested && !run.StopRequested {
		return nil
	}
	run = current
	session, found, err = store.GetSession(ctx, session.ID)
	if err != nil {
		return block("ownership", err)
	}
	if !found || !ownsRun(session, run) {
		return block("ownership", errors.New("Automation worker changed"))
	}
	if owner.LaunchInFlight(session.ID) {
		return nil
	}
	ready := session.AutomationLaunchCompleted && session.ProvisionState.WithDefault() == domain.SessionProvisionReady
	if !ready && !expired && !session.IsTerminated && launchErr == nil {
		return nil
	}
	if ready && run.WorktreeProjectID != "" && (session.Metadata.WorkspacePath == "" || len(run.Repositories) == 0) {
		return block("ownership", errors.New("Missing worktree reservation or repository evidence"))
	}
	if ready && run.Status == domain.AutomationRunSpawning {
		if _, err = store.MarkAutomationRunRunning(ctx, run.ID, session.ID, session.CreatedAt); err != nil {
			return block("adopt", err)
		}
	}
	var turn domain.AutomationTurn
	if run.TurnResult != "" {
		if json.Unmarshal([]byte(run.TurnResult), &turn) != nil || turn.SessionID != session.ID || turn.ID != run.ID {
			return block("capture", errors.New("Assigned turn receipt does not match the worker"))
		}
		if turn.Outcome == "completed" && !ready {
			return block("ownership", errors.New("Completed turn has no ready worker"))
		}
	} else {
		// A failed write can leave the original answer with the owner. Never
		// synthesize cancellation until we have checked that recovery record.
		pending, err := owner.PendingAutomationTurn(ctx, session.ID, run.ID)
		if err != nil {
			return block("capture", err)
		}
		if pending != nil {
			if !ready || pending.ID != run.ID || pending.SessionID != session.ID {
				return block("capture", errors.New("Unverified pending turn"))
			}
			turn = *pending
		} else {
			if now.Before(session.CreatedAt) {
				now = session.CreatedAt
			}
			turn = domain.AutomationTurn{Brief: session.Metadata.Prompt, ID: run.ID, SessionID: session.ID, StartedAt: session.CreatedAt, FinishedAt: now, Outcome: "cancelled", Error: "Assigned Chat turn interrupted before result capture"}
			// An interrupted checkout can have durable pins but no delivered prompt.
			if !ready && run.WorktreeProjectID != "" {
				turn.Brief = ""
			}
			if !run.StopRequested && (launchErr != nil || !ready) {
				turn.Outcome, turn.Error = "failed", "Worker provisioning interrupted"
				if launchErr != nil {
					turn.Error = runError(launchErr)
				}
			}
		}
		if err := store.CaptureAutomationTurn(ctx, turn); err != nil {
			return block("capture", err)
		}
	}
	if now.Before(turn.FinishedAt) {
		now = turn.FinishedAt
	}
	if !session.IsTerminated {
		if _, err := owner.Kill(ctx, session.ID); err != nil {
			return block("stop", err)
		}
	}
	stopped, found, err := store.GetSession(ctx, session.ID)
	if err != nil {
		return block("stop", err)
	}
	if !found || !ownsRun(stopped, run) || !stopped.IsTerminated || owner.LaunchInFlight(session.ID) {
		return block("stop", errors.New("Worker stop has not been confirmed"))
	}
	if err := owner.ReclaimAutomation(ctx, session.ID, run.ID); err != nil {
		return block("cleanup", err)
	}
	if turn.Outcome == "completed" && turn.Answer != "" {
		return store.RecordAutomationStage(ctx, run, "completed", "", domain.AutomationRunCompleted, now)
	}
	if run.StopRequested {
		return store.RecordAutomationStage(ctx, run, "cancelled", "", domain.AutomationRunCancelled, now)
	}
	stage := "turn"
	if !ready {
		stage = "provision"
	}
	return store.RecordAutomationStage(ctx, run, stage, turn.Error, domain.AutomationRunFailed, now)
}

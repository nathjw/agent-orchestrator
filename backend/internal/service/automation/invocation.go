package automation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type invocationStore interface {
	schedulerStore
	ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
	CleanupOwnedControllerWork(context.Context, domain.SessionID, string, string, bool, time.Time) (bool, error)
	GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
	CaptureAutomationTurn(context.Context, domain.AutomationTurn) error
	RecordAutomationStage(context.Context, domain.AutomationRun, string, string, domain.AutomationRunStatus, time.Time) error
	RecoverInvocationClaim(context.Context, domain.AutomationRun, time.Time) error
}

type invocationOwner interface {
	SessionSpawner

	PendingAutomationTurn(context.Context, domain.SessionID, domain.AutomationRunID) (*domain.AutomationTurn, error)
	ReclaimAutomation(context.Context, domain.SessionID, domain.AutomationRunID) error
}

func (s *Service) dispatchInvocation(ctx context.Context, store invocationStore, v domain.AutomationVersion, run domain.AutomationRun, now time.Time) error {
	if !ValidCheckpointClaim(v, run) {
		return store.RecordAutomationStage(ctx, run, "checkpoint-input", "Checkpoint missing, invalid or revoked. Review or reset the selected conversation or file.", domain.AutomationRunFailed, now)
	}
	var launchErr error
	owner, ok := s.spawner.(invocationOwner)
	if !ok || v.DraftGrant != nil && v.DraftGrant.HostID != s.hostID || !domain.RestrictedAutomation(v.Target) || v.ProjectID != run.WorktreeProjectID || (v.Target == domain.AutomationStandalone) != run.Standalone {
		launchErr = errors.New("Scheduled Chat unavailable")
	} else if err := s.validateAgent(ctx, domain.Automation{
		ID: v.AutomationID, ContinueConversation: v.ContinueConversation, CompactAfterSuccess: v.CompactAfterSuccess, CheckpointName: v.CheckpointName, CheckpointHead: run.Checkpoint,
		ApprovalMode: v.ApprovalMode, UseMemories: v.UseMemories, MemoryScope: v.MemoryScope,
		Target: v.Target, ProjectID: v.ProjectID, Kind: v.Kind, Harness: v.Harness,
		AccountID: v.AccountID, Model: v.Model, Mode: v.Mode, Effort: v.Effort,
	}); err != nil {
		launchErr = err
	} else {
		session, _, _, err := owner.Spawn(ctx, WorkerConfig(v, run))
		if err != nil {
			launchErr = errors.New("Scheduled Chat launch failed. Check the login, model, approval policy and memory settings.")
			if v.ContinueConversation {
				launchErr = errors.New("Could not start verified continuation. Check signed-in login, model, permissions, memories and full provider history. Reset or turn off continuation to start fresh.")
			}
		}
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
	return rec.AutomationInvocation && rec.ID != "" && rec.ProjectID == run.WorktreeProjectID && rec.Mode == domain.SessionModeChat &&
		rec.Kind == domain.KindWorker && rec.TaskParentID == "" && rec.Metadata.RuntimeHandleID == "" &&
		rec.Metadata.RuntimeLaunchID == "" &&
		rec.AutomationRunID != nil && *rec.AutomationRunID == run.ID && (run.SessionID == nil || *run.SessionID == rec.ID)
}

// Reconcile the durable owner and exact Chat turn before releasing the claim.
func (s *Service) reconcileInvocation(ctx context.Context, store invocationStore, run domain.AutomationRun, now time.Time, launchErr error) error {
	block := func(stage string, cause error) error {
		return errors.Join(cause, store.RecordAutomationStage(ctx, run, stage, "Scheduled session "+stage+" could not be confirmed", "", now))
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
		if turn.Outcome == "completed" && (turn.TurnID == "" || run.ChatTurnID != turn.TurnID) {
			return block("ownership", errors.New("Completed turn has no matching Chat turn"))
		}
	} else {
		// A failed write can leave the original answer with the owner. Never
		// synthesize cancellation until we have checked that recovery record.
		pending, err := owner.PendingAutomationTurn(ctx, session.ID, run.ID)
		if errors.Is(err, domain.ErrAutomationTurnActive) {
			if ready || !expired && launchErr == nil {
				return nil
			}
			if _, err := owner.Kill(ctx, session.ID); err != nil {
				return block("stop", err)
			}
			pending, err = owner.PendingAutomationTurn(ctx, session.ID, run.ID)
		}
		if err != nil {
			return block("capture", err)
		}
		if pending != nil {
			if pending.ID != run.ID || pending.SessionID != session.ID || pending.TurnID == "" || pending.TurnID != run.ChatTurnID {
				return block("capture", errors.New("Unverified pending turn"))
			}
			turn = *pending
		} else {
			if now.Before(session.CreatedAt) {
				now = session.CreatedAt
			}
			turn = domain.AutomationTurn{TurnID: run.ChatTurnID, Brief: session.Metadata.Prompt, ID: run.ID, SessionID: session.ID, StartedAt: session.CreatedAt, FinishedAt: now, Outcome: "cancelled", Error: "Assigned Chat turn interrupted before result capture"}
			// An interrupted checkout can have durable pins but no delivered prompt.
			if !ready && run.WorktreeProjectID != "" {
				turn.Brief = ""
			}
			if ready {
				turn.EffectiveApprovalMode = session.Metadata.Permissions
			}
			if !run.StopRequested && (launchErr != nil || !ready) {
				turn.Outcome, turn.Error = "failed", "Worker provisioning interrupted"
				if launchErr != nil {
					turn.Error = runError(launchErr)
				}
				if run.WorktreeProjectID != "" && session.ProvisionState == domain.SessionProvisionFailed && session.ProvisionError != "" {
					turn.Error = runError(errors.New(session.ProvisionError))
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
	var compaction string
	if ready && !run.StopRequested && turn.Outcome == "completed" && turn.Answer != "" && run.Checkpoint != nil && run.Checkpoint.Compaction != nil {
		compaction, err = s.compactCandidate(ctx, run, session, now)
		if err != nil || compaction == "compacting" {
			return err
		}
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
	// A detached provider has no controller to project its final stop.
	// Only interrupt unfinished work once termination and ownership are proven.
	if run.Checkpoint != nil && run.Checkpoint.Compaction != nil && run.ChatTurnID != "" && (compaction == "failed" || run.StopRequested) {
		conv, err := store.ConversationForSession(ctx, stopped.ID)
		if err != nil {
			return block("cleanup", err)
		}
		owned, err := store.CleanupOwnedControllerWork(ctx, stopped.ID, conv.ID, stopped.Metadata.ControllerGeneration, true, now)
		if err != nil {
			return block("cleanup", err)
		}
		if !owned {
			return block("cleanup", domain.ErrSessionChanged)
		}
	}
	if err := owner.ReclaimAutomation(ctx, session.ID, run.ID); err != nil {
		return block("cleanup", err)
	}
	if run.StopRequested && run.Checkpoint != nil {
		return store.RecordAutomationStage(ctx, run, "cancelled", "", domain.AutomationRunCancelled, now)
	}
	if compaction == "failed" {
		return store.RecordAutomationStage(ctx, run, "checkpoint-compaction", "Work completed but conversation compaction could not be verified. The previous checkpoint is unchanged. Turn off compaction for future runs to keep full history.", domain.AutomationRunFailed, now)
	}
	if turn.Outcome == "completed" && turn.Answer != "" {
		if run.Checkpoint != nil {
			return finalizeCheckpoint(ctx, store, run, stopped, ready, now)
		}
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

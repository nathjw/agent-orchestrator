package workqueue

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Completed delivery and execution ownership are separate facts. This path may
// stop/restore a follow-up even while a different item owns its original lane.
func (s *Service) reconcileFollowup(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	if !item.Settings.TaskType.Eligibility().AutoMerge {
		return false, nil
	}
	current, found, err := s.d.Store.GetWorkQueueItem(ctx, item.ID)
	if err != nil || !found || current.State != "completed" {
		return false, err
	}
	q, found, err := s.d.Store.GetWorkQueue(ctx, item.ProjectID)
	if err != nil || !found {
		return false, err
	}
	pause, paused, err := s.d.Store.GetWorkQueuePause(ctx, item.ID)
	if err != nil {
		return false, err
	}
	if paused && current.CancelRequested && (pause.Stopped || pause.Cancelled) {
		invalidated, err := s.d.Store.InvalidateWorkQueueFollowupCancellation(ctx, current, pause.Generation)
		if err != nil || invalidated {
			return invalidated, err
		}
	}
	if paused && pause.Cancelled {
		return false, nil
	}
	if strings.HasPrefix(current.Error, manualInterventionPrefix) {
		// A manual fence cannot authorize automatic restoration. Explicit
		// Cancel rearms one cleanup attempt without adding a completed Retry.
		reason := strings.TrimPrefix(current.Error, manualInterventionPrefix)
		cleanupFailed := strings.HasPrefix(reason, "Follow-up stop failed:") || strings.HasPrefix(reason, "Follow-up delivery failed:") || strings.HasPrefix(reason, "Follow-up cancel failed:")
		if current.CancelRequested {
			// Discovering a failed input must not consume an explicit Cancel's
			// cleanup attempt. Only a failed shutdown operation fences that attempt.
			if current.RuntimeFailures > 0 && cleanupFailed {
				return false, nil
			}
		} else {
			if q.Running || paused && pause.Stopped || cleanupFailed {
				return false, nil
			}
			// A Stop after failed/partial restoration must still confirm
			// shutdown once. Failure retains ownership and the manual reason.
		}
	}
	if !q.Running || current.CancelRequested {
		starting, err := s.d.Runtime.Starting(ctx, current)
		if err != nil {
			return s.followupRuntimeError(ctx, current, "delivery", err)
		}
		if starting {
			return s.clearFollowupError(ctx, current, "delivery")
		}
		generation := q.Generation
		// Retain the first pre-stop owners across later Stop/Start intent epochs.
		if paused {
			generation = pause.Generation
		}
		changed := false
		if !paused || !pause.Stopped {
			if err := s.d.Runtime.Stop(ctx, current, generation); err != nil {
				return s.followupRuntimeError(ctx, current, "stop", err)
			}
			changed = true
		}
		if current.CancelRequested {
			if err := s.d.Runtime.Cancel(ctx, current.ID); err != nil {
				diagnostic, err := s.followupRuntimeError(ctx, current, "cancel", err)
				return changed || diagnostic, err
			}
			if err := s.d.Store.CompleteWorkQueueFollowupCancellation(ctx, current, generation, s.d.Now().UTC()); err != nil {
				return changed, err
			}
			return true, nil
		}
		cleared, err := s.clearFollowupError(ctx, current, "delivery", "stop")
		return changed || cleared, err
	}
	if paused && current.Settings.UnboundImplementation() {
		return false, nil
	}
	if paused {
		if err := s.d.Runtime.Resume(ctx, current, q.Generation); err != nil {
			return s.followupRuntimeError(ctx, current, "resume", err)
		}
		_, err = s.clearFollowupError(ctx, current, "delivery", "stop", "resume", "cancel")
		return true, err
	}
	return s.clearFollowupError(ctx, current, "delivery", "stop", "resume", "cancel")
}

// A persistent completed-follow-up failure requires explicit recovery. Keep its
// history and ownership without making later sweeps retry application failures.
func (s *Service) followupRuntimeError(ctx context.Context, item domain.WorkQueueItem, operation string, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, errRecoveryPending) || errors.Is(err, domain.ErrWorkQueueConflict) {
		return false, nil
	}
	prefix := "Follow-up " + operation + " failed: "
	message := manualInterventionPrefix + prefix + domain.BoundCoordinationText(err.Error(), 400) + ". In Work queue, open Completed and choose Cancel follow-up to stop it or retry failed stopping. Inspect the task lead and its receipts; a person must correct the blocker. Agents must not diagnose application failures."
	if operation == "stop" {
		message += " The task may still be running."
	}
	if strings.HasPrefix(item.Error, manualInterventionPrefix) {
		message += " Previous manual reason: " + strings.TrimPrefix(item.Error, manualInterventionPrefix)
	}
	if item.RuntimeFailures < runtimeRetryLimit {
		item.RuntimeFailures++
	}
	changed, saveErr := s.d.Store.SetWorkQueueFollowupError(ctx, item, domain.BoundCoordinationText(message, 1000), s.d.Now().UTC())
	if changed {
		slog.WarnContext(ctx, "work queue: follow-up runtime", "item", item.ID, "operation", operation, "error", err)
	}
	return changed, saveErr
}

func (s *Service) clearFollowupError(ctx context.Context, item domain.WorkQueueItem, operations ...string) (bool, error) {
	for _, operation := range operations {
		if strings.HasPrefix(item.Error, "Follow-up "+operation+" failed: ") {
			return s.d.Store.SetWorkQueueFollowupError(ctx, item, "", s.d.Now().UTC())
		}
	}
	return false, nil
}

// Capture completed follow-up ownership without rewriting completed history or
// recapturing already-paused controllers as an empty/new ownership set.
func (s *Service) captureFollowups(ctx context.Context, project domain.ProjectID, generation int64) error {
	items, err := s.d.Store.ListWorkQueueFollowupOwners(ctx, project)
	if err != nil {
		return err
	}
	for _, item := range items {
		_, paused, err := s.d.Store.GetWorkQueuePause(ctx, item.ID)
		if err != nil {
			return err
		}
		if !paused && !item.Settings.UnboundImplementation() {
			if err := s.d.Runtime.Capture(ctx, item, generation); err != nil {
				return err
			}
		}
	}
	return nil
}

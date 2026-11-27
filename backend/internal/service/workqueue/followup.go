package workqueue

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Completed delivery and execution ownership are separate facts. This path may
// stop/restore a follow-up even while a different item owns its original lane.
func (s *Service) reconcileFollowup(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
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
	if !q.Running || current.CancelRequested {
		starting, err := s.d.Runtime.Starting(ctx, item.ID)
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
	if paused {
		if err := s.d.Runtime.Resume(ctx, current, q.Generation); err != nil {
			return s.followupRuntimeError(ctx, current, "resume", err)
		}
		_, err = s.clearFollowupError(ctx, current, "delivery", "stop", "resume", "cancel")
		return true, err
	}
	return s.clearFollowupError(ctx, current, "delivery", "stop", "resume", "cancel")
}

// Retained ownership is retried on later sweeps. One runtime failure must not
// prevent other owners from honoring Stop, completing or admitting new work.
func (s *Service) followupRuntimeError(ctx context.Context, item domain.WorkQueueItem, operation string, err error) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if errors.Is(err, errRecoveryPending) || errors.Is(err, domain.ErrWorkQueueConflict) {
		return false, nil
	}
	prefix := "Follow-up " + operation + " failed: "
	message := prefix + domain.BoundCoordinationText(err.Error(), 1000) + ". Inspect the task lead and its work receipts; correct the blocker or cancel the follow-up."
	if operation == "stop" {
		message += " The task may still be running."
	}
	now := s.d.Now().UTC()
	// Errors can contain changing timestamps. Do not turn diagnostic updates
	// into a CDC-driven retry loop; refresh the same operation at sweep cadence.
	if item.Error == message || strings.HasPrefix(item.Error, prefix) && now.Sub(item.UpdatedAt) < 30*time.Second {
		return false, nil
	}
	changed, saveErr := s.d.Store.SetWorkQueueFollowupError(ctx, item, message, now)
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
		if !paused {
			if err := s.d.Runtime.Capture(ctx, item, generation); err != nil {
				return err
			}
		}
	}
	return nil
}

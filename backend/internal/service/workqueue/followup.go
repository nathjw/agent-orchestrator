package workqueue

import (
	"context"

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
	if !q.Running || current.CancelRequested {
		starting, err := s.d.Runtime.Starting(ctx, item.ID)
		if err != nil || starting {
			return false, err
		}
		changed := false
		if !paused || !pause.Stopped {
			generation := q.Generation
			// Retain the first pre-stop owners across later Stop/Start intent epochs.
			if paused {
				generation = pause.Generation
			}
			if err := s.d.Runtime.Stop(ctx, current, generation); err != nil {
				return false, err
			}
			changed = true
		}
		if current.CancelRequested {
			if err := s.d.Runtime.Cancel(ctx, current.ID); err != nil {
				return changed, err
			}
			if err := s.d.Store.ClearWorkQueuePause(ctx, current.ID); err != nil {
				return changed, err
			}
			return true, nil
		}
		return changed, nil
	}
	if paused {
		if err := s.d.Runtime.Resume(ctx, current, q.Generation); err != nil {
			return false, err
		}
		return true, nil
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

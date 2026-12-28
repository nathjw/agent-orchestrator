package workqueue

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// saveRestoration preserves the failed operation's retry clock and diagnostic
// while controller ownership changes. The next workflow attempt owns recovery.
func (s *Service) saveRestoration(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	if i.RuntimeFailures == 0 {
		return s.save(ctx, i)
	}
	err := s.d.Store.UpdateWorkQueueItem(ctx, i)
	return err == nil, err
}

// Recover fences previously running work before the coordinator observes old
// turns. Known live controllers are adopted; unknown probes never prove death.
func (s *Service) Recover(ctx context.Context) error {
	queues, err := s.d.Store.ListScheduledWorkQueues(ctx)
	if err != nil {
		return err
	}
	for _, q := range queues {
		if err := s.captureFollowups(ctx, q.ProjectID, q.Generation); err != nil {
			return err
		}
		if !q.Running {
			continue
		}
		items, err := s.d.Store.ListActiveWorkQueueItems(ctx, q.ProjectID)
		if err != nil {
			return err
		}
		for _, i := range items {
			// Adoption needs the original running phase and terminal receipts.
			// Pausing an unbound item would both hide receipts and arm Resume.
			if i.Phase == "running" && !i.Settings.UnboundImplementation() {
				i.Phase = "paused"
				if _, err := s.saveRestoration(ctx, i); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// PrepareShutdown records resumable controller ownership before Chat detaches.
// Desired Running/Stopped intent survives replacement unchanged.
func (s *Service) PrepareShutdown(ctx context.Context) error {
	queues, err := s.d.Store.ListScheduledWorkQueues(ctx)
	if err != nil {
		return err
	}
	for _, q := range queues {
		if !q.Running {
			// Stop may be saved just before detach. Capture its live follow-up
			// owners before generic controller cleanup interrupts their turns.
			if err := s.captureFollowups(ctx, q.ProjectID, q.Generation); err != nil {
				return err
			}
			continue
		}
		items, err := s.d.Store.ListActiveWorkQueueItems(ctx, q.ProjectID)
		if err != nil {
			return err
		}
		followups, err := s.d.Store.ListWorkQueueFollowupOwners(ctx, q.ProjectID)
		if err != nil {
			return err
		}
		if len(items) == 0 && len(followups) == 0 {
			continue
		}
		q, err = s.d.Store.AdvanceWorkQueueEpoch(ctx, q.ProjectID, s.d.Now().UTC())
		if err != nil {
			return err
		}
		if err := s.captureFollowups(ctx, q.ProjectID, q.Generation); err != nil {
			return err
		}
		for _, i := range items {
			if i.Phase != "running" || i.Settings.UnboundImplementation() {
				continue
			}
			i.Phase = "paused"
			if _, err := s.saveRestoration(ctx, i); err != nil {
				return err
			}
			if err := s.d.Runtime.Capture(ctx, i, q.Generation); err != nil {
				return err
			}
		}
	}
	return nil
}

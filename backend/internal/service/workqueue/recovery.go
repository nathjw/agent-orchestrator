package workqueue

import (
	"context"
)

// Recover fences previously running work before the coordinator observes old
// turns. Known live controllers are adopted; unknown probes never prove death.
func (s *Service) Recover(ctx context.Context) error {
	queues, err := s.d.Store.ListScheduledWorkQueues(ctx)
	if err != nil {
		return err
	}
	for _, q := range queues {
		if !q.Running {
			continue
		}
		items, err := s.d.Store.ListActiveWorkQueueItems(ctx, q.ProjectID)
		if err != nil {
			return err
		}
		for _, i := range items {
			if i.Phase == "running" {
				i.Phase = "paused"
				if _, err := s.save(ctx, i); err != nil {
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
			continue
		}
		items, err := s.d.Store.ListActiveWorkQueueItems(ctx, q.ProjectID)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			continue
		}
		q, err = s.d.Store.AdvanceWorkQueueEpoch(ctx, q.ProjectID, s.d.Now().UTC())
		if err != nil {
			return err
		}
		for _, i := range items {
			if i.Phase != "running" {
				continue
			}
			i.Phase = "paused"
			if _, err := s.save(ctx, i); err != nil {
				return err
			}
			if err := s.d.Runtime.Capture(ctx, i, q.Generation); err != nil {
				return err
			}
		}
	}
	return nil
}

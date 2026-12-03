// Package taskbudget enforces one reported-USD budget across a task's owners.
package taskbudget

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Store persists task budgets and their shutdown intent.
type Store interface {
	TaskCostLimit(context.Context, domain.SessionID) (domain.TaskCostLimit, error)
	SetTaskCostLimit(context.Context, domain.SessionID, *int64) (domain.TaskCostLimit, error)
	ReconcileTaskCostLimits(context.Context) ([]domain.TaskCostLimit, error)
	ConfirmTaskCostStop(context.Context, domain.TaskCostLimit) error
	HarnessCostSettings(context.Context) ([]domain.HarnessCostSetting, error)
	SetHarnessCostSetting(context.Context, domain.AgentHarness, bool) error
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
}

// Notifier publishes and resolves actionable budget notices.
type Notifier interface {
	Notify(context.Context, ports.NotificationIntent) error
	Resolve(context.Context, ports.NotificationResolution) error
}

// Service coordinates durable budget holds and task-wide shutdown.
type Service struct {
	Store         Store
	Stop          func(context.Context, domain.SessionID) error
	Notifications Notifier
	mu            sync.Mutex
	taskLocks     map[domain.SessionID]chan struct{}
}

// Get returns the task-wide reported spend and limit.
func (s *Service) Get(ctx context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	return s.Store.TaskCostLimit(ctx, id)
}

// Set applies an explicit user budget change and resolves released holds.
func (s *Service) Set(ctx context.Context, id domain.SessionID, limit *int64) (domain.TaskCostLimit, error) {
	unlock, err := s.lockTask(ctx, id)
	if err != nil {
		return domain.TaskCostLimit{}, err
	}
	defer unlock()
	previous, err := s.Store.TaskCostLimit(ctx, id)
	if err != nil {
		return domain.TaskCostLimit{}, err
	}
	b, err := s.Store.SetTaskCostLimit(ctx, id, limit)
	if err != nil {
		return b, err
	}
	if previous.Reached && !b.Reached && s.Notifications != nil {
		err = s.Notifications.Resolve(ctx, ports.NotificationResolution{Type: domain.NotificationNeedsInput, SessionID: id})
	}
	return b, err
}

// Harnesses returns host-local cost inclusion overrides.
func (s *Service) Harnesses(ctx context.Context) ([]domain.HarnessCostSetting, error) {
	return s.Store.HarnessCostSettings(ctx)
}

// SetHarness controls whether this host counts a harness's reported costs.
func (s *Service) SetHarness(ctx context.Context, h domain.AgentHarness, counts bool) error {
	return s.Store.SetHarnessCostSetting(ctx, h, counts)
}

// Reconcile also retries unfinished stops after a daemon restart. A confirmed
// stop never clears a budget hold: a person must edit the limit to release it.
func (s *Service) Reconcile(ctx context.Context) error {
	budgets, err := s.Store.ReconcileTaskCostLimits(ctx)
	failures := []error{err}
	// Successful observations still require shutdown if another task was busy.
	for _, b := range budgets {
		if err := s.reconcileTask(ctx, b.TaskID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (s *Service) lockTask(ctx context.Context, id domain.SessionID) (func(), error) {
	s.mu.Lock()
	if s.taskLocks == nil {
		s.taskLocks = make(map[domain.SessionID]chan struct{})
	}
	lock := s.taskLocks[id]
	if lock == nil {
		lock = make(chan struct{}, 1)
		s.taskLocks[id] = lock
	}
	s.mu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Service) reconcileTask(ctx context.Context, id domain.SessionID) error {
	unlock, err := s.lockTask(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	// A user may have edited the policy since the scan. Serialize effects only
	// against this task and use its current revision for shutdown confirmation.
	b, err := s.Store.TaskCostLimit(ctx, id)
	if err != nil || !b.Reached {
		return err
	}
	rec, found, err := s.Store.GetSession(ctx, id)
	if err != nil || !found {
		return err
	}
	var failures []error
	if s.Notifications != nil {
		err = s.Notifications.Notify(ctx, ports.NotificationIntent{Type: domain.NotificationNeedsInput, SessionID: id, ProjectID: rec.ProjectID, SessionDisplayName: rec.DisplayName, SourceKey: fmt.Sprintf("task-cost:%s:%d", id, b.Revision), FailureReason: fmt.Sprintf("Reported task cost is $%.2f. All task agents and reviewers are being stopped. Raise or remove the limit in the inspector, then resume the task.", b.ReportedCostUSD)})
		failures = append(failures, err)
	}
	if b.StopPending {
		if s.Stop == nil {
			return errors.Join(append(failures, errors.New("task budget stop unavailable"))...)
		}
		if err = s.Stop(ctx, id); err != nil {
			return errors.Join(append(failures, err)...)
		}
		failures = append(failures, s.Store.ConfirmTaskCostStop(ctx, b))
	}
	return errors.Join(failures...)
}

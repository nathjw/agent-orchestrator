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
}

// Get returns the task-wide reported spend and limit.
func (s *Service) Get(ctx context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	return s.Store.TaskCostLimit(ctx, id)
}

// Set applies an explicit user budget change and resolves released holds.
func (s *Service) Set(ctx context.Context, id domain.SessionID, limit *int64) (domain.TaskCostLimit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	s.mu.Lock()
	defer s.mu.Unlock()
	budgets, err := s.Store.ReconcileTaskCostLimits(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, b := range budgets {
		rec, found, e := s.Store.GetSession(ctx, b.TaskID)
		if e != nil {
			failures = append(failures, e)
			continue
		}
		if !found {
			continue
		}
		if s.Notifications != nil {
			e = s.Notifications.Notify(ctx, ports.NotificationIntent{Type: domain.NotificationNeedsInput, SessionID: b.TaskID, ProjectID: rec.ProjectID, SessionDisplayName: rec.DisplayName, SourceKey: fmt.Sprintf("task-cost:%s:%d", b.TaskID, b.Revision), FailureReason: fmt.Sprintf("Reported task cost is $%.2f. All task agents and reviewers are being stopped. Raise or remove the limit in the inspector, then resume the task.", b.ReportedCostUSD)})
			if e != nil {
				failures = append(failures, e)
			}
		}
		if b.StopPending {
			if s.Stop == nil {
				failures = append(failures, errors.New("task budget stop unavailable"))
				continue
			}
			if e = s.Stop(ctx, b.TaskID); e != nil {
				failures = append(failures, e)
				continue
			}
			if e = s.Store.ConfirmTaskCostStop(ctx, b); e != nil {
				failures = append(failures, e)
			}
		}
	}
	return errors.Join(failures...)
}

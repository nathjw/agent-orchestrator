package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type recoveryFailureRuntime struct {
	*fakeRuntime
	operation              string
	failing, ownershipWait bool
	calls                  int
	restored, captured     []domain.WorkQueueItem
}

func (r *recoveryFailureRuntime) operationError() error {
	r.calls++
	if r.failing {
		return errors.New(r.operation + " operation unavailable")
	}
	return nil
}

func (r *recoveryFailureRuntime) Merge(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	if r.operation == "merge" {
		return r.operationError()
	}
	return r.fakeRuntime.Merge(ctx, i, generation)
}

func (r *recoveryFailureRuntime) Ready(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	if r.operation == "readiness" {
		return false, r.operationError()
	}
	return r.fakeRuntime.Ready(ctx, i)
}

func (r *recoveryFailureRuntime) Progress(ctx context.Context, i domain.WorkQueueItem) (Progress, error) {
	if r.operation == "progress" {
		return Progress{State: "active"}, r.operationError()
	}
	return r.fakeRuntime.Progress(ctx, i)
}

func (r *recoveryFailureRuntime) Resume(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	r.restored = append(r.restored, i)
	if r.ownershipWait {
		return errRecoveryPending
	}
	return r.fakeRuntime.Resume(ctx, i, generation)
}

func (r *recoveryFailureRuntime) Capture(_ context.Context, i domain.WorkQueueItem, _ int64) error {
	r.captured = append(r.captured, i)
	return nil
}

func recoveryFailureFixture(t *testing.T, operation string, failures int64) (*Service, *sqlite.Store, *recoveryFailureRuntime, domain.WorkQueueItem, *time.Time) {
	t.Helper()
	s, st, base := fixture(t)
	now := time.Now().UTC()
	s.d.Now = func() time.Time { return now }
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	settings := settingsFixture()
	settings.AutoMerge = operation == "merge"
	i, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "recovery-budget", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement the saved assignment", Settings: &settings})
	if err != nil {
		t.Fatal(err)
	}
	add(t, s, "waiting-after-recovery", i.LaneID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, "orchestrator"); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	base.ready[i.ID] = operation == "merge"
	rt := &recoveryFailureRuntime{fakeRuntime: base, operation: operation, failing: true}
	s.d.Runtime = rt
	for attempt := int64(1); attempt <= failures; attempt++ {
		if attempt > 1 {
			previous := read(t, s, i.ID)
			now = previous.UpdatedAt.Add(time.Duration(previous.RuntimeFailures) * 30 * time.Second)
		}
		sweep(t, s, 1)
		if current := read(t, s, i.ID); current.Phase != "running" || current.RuntimeFailures != attempt || rt.calls != int(attempt) {
			t.Fatal("could not prepare a failed running operation", current, rt.calls)
		}
	}
	return s, st, rt, read(t, s, i.ID), &now
}

func replaceBudgetDaemon(t *testing.T, s *Service, graceful bool) *Service {
	t.Helper()
	if graceful {
		if err := s.PrepareShutdown(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	s = New(s.d)
	if err := s.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func assertRestoredBudget(t *testing.T, actual, failed domain.WorkQueueItem) {
	t.Helper()
	if actual.RuntimeFailures != failed.RuntimeFailures || actual.Error != failed.Error || !actual.UpdatedAt.Equal(failed.UpdatedAt) || actual.LeadSessionID != failed.LeadSessionID || actual.Attempt != failed.Attempt || actual.DispatchID != failed.DispatchID {
		t.Fatal("controller restoration changed failure context or assignment", actual, failed)
	}
}

func TestRunningFailureBudgetSurvivesDaemonRecovery(t *testing.T) {
	for _, operation := range []string{"merge", "readiness", "progress"} {
		for _, graceful := range []bool{false, true} {
			for _, initial := range []int64{1, 2} {
				t.Run(fmt.Sprintf("%s/graceful-%t/count-%d", operation, graceful, initial), func(t *testing.T) {
					s, st, rt, i, now := recoveryFailureFixture(t, operation, initial)
					for count := initial; count < runtimeRetryLimit; count++ {
						failed := read(t, s, i.ID)
						s = replaceBudgetDaemon(t, s, graceful)
						if paused := read(t, s, i.ID); paused.Phase != "paused" {
							t.Fatal("real daemon recovery did not pause the failed item", paused)
						} else {
							assertRestoredBudget(t, paused, failed)
						}
						*now = failed.UpdatedAt.Add(time.Duration(count)*30*time.Second - time.Second)
						restores := len(rt.restored)
						sweep(t, s, 3)
						if rt.calls != int(count) || len(rt.restored) != restores {
							t.Fatal("replacement bypassed the original retry deadline")
						}
						*now = now.Add(time.Second)
						sweep(t, s, 1)
						resumed := read(t, s, i.ID)
						if resumed.Phase != "running" || rt.calls != int(count) {
							t.Fatal("controller restoration retried the wrong operation", resumed, rt.calls)
						}
						assertRestoredBudget(t, resumed, failed)
						// The original deadline has elapsed. The operation itself must
						// retry immediately, without a fresh delay from Resume.
						sweep(t, s, 1)
						if current := read(t, s, i.ID); current.RuntimeFailures != count+1 || rt.calls != int(count+1) {
							t.Fatal("replacement erased the original operation budget", current, rt.calls)
						}
					}
					blocked := read(t, s, i.ID)
					if blocked.Phase != "blocked" || !strings.HasPrefix(blocked.Error, manualInterventionPrefix) || blocked.LeadSessionID != i.LeadSessionID || !view(t, s).Queue.Running {
						t.Fatal("persistent failure did not exhaust to a durable manual fence", blocked)
					}
					s = replaceBudgetDaemon(t, s, graceful)
					*now = now.Add(time.Hour)
					sweep(t, s, 8)
					if rt.calls != 3 || rt.launches != 1 || rt.messages != 0 || len(rt.notices) != 0 || read(t, s, i.ID).Revision != blocked.Revision {
						t.Fatal("recovery replayed work or revisited an exhausted failure")
					}
					if graceful && len(rt.captured) != int(runtimeRetryLimit-initial) {
						t.Fatal("graceful replacement did not capture the original controllers", rt.captured)
					}
					page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
					if err != nil || len(page.Notifications) != 1 || page.Notifications[0].Type != domain.NotificationWorkQueueFailed {
						t.Fatal("recovery failure notice missing or duplicated", page, err)
					}
				})
			}
		}
	}
}

func TestDaemonRecoveryPreservesRetryDeadline(t *testing.T) {
	for _, graceful := range []bool{false, true} {
		for _, failures := range []int64{1, 2} {
			t.Run(fmt.Sprintf("graceful-%t/count-%d", graceful, failures), func(t *testing.T) {
				s, _, _, i, now := recoveryFailureFixture(t, "readiness", failures)
				*now = now.Add(10 * time.Second)
				s = replaceBudgetDaemon(t, s, graceful)
				assertRestoredBudget(t, read(t, s, i.ID), i)
			})
		}
	}
}

func TestRecoveredWorkflowSuccessClearsRetryBudget(t *testing.T) {
	for _, operation := range []string{"merge", "readiness", "progress"} {
		for _, graceful := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/graceful-%t", operation, graceful), func(t *testing.T) {
				s, _, rt, i, now := recoveryFailureFixture(t, operation, 2)
				s = replaceBudgetDaemon(t, s, graceful)
				rt.failing = false
				*now = i.UpdatedAt.Add(time.Minute)
				sweep(t, s, 1)
				assertRestoredBudget(t, read(t, s, i.ID), i)
				sweep(t, s, 1)
				if current := read(t, s, i.ID); current.RuntimeFailures != 0 || current.Error != "" || rt.calls != 3 || rt.launches != 1 {
					t.Fatal("actual successful retry did not clear the budget", current, rt.calls)
				}
			})
		}
	}
}

func TestRecoveryOwnershipWaitDoesNotResetBudget(t *testing.T) {
	for _, graceful := range []bool{false, true} {
		for _, failures := range []int64{1, 2} {
			t.Run(fmt.Sprintf("graceful-%t/count-%d", graceful, failures), func(t *testing.T) {
				s, _, rt, i, now := recoveryFailureFixture(t, "readiness", failures)
				s = replaceBudgetDaemon(t, s, graceful)
				paused := read(t, s, i.ID)
				rt.ownershipWait = true
				*now = i.UpdatedAt.Add(time.Duration(failures) * 30 * time.Second)
				sweep(t, s, 3)
				if current := read(t, s, i.ID); current.Revision != paused.Revision || current.RuntimeFailures != failures || current.Error != i.Error || rt.calls != int(failures) || view(t, s).Queue.Error != "" {
					t.Fatal("expected restoration wait changed the failed operation", current)
				}
				rt.ownershipWait = false
				sweep(t, s, 1)
				assertRestoredBudget(t, read(t, s, i.ID), i)
				sweep(t, s, 1)
				if current := read(t, s, i.ID); current.RuntimeFailures != failures+1 || rt.calls != int(failures+1) {
					t.Fatal("wait or Resume reset the operation budget", current, rt.calls)
				}
			})
		}
	}
}

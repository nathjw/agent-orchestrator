package workqueue

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
)

type shutdownFailureRuntime struct {
	*fakeRuntime
	stage                       string
	failed                      atomic.Bool
	leads, stops, cancellations atomic.Int64
}

func (r *shutdownFailureRuntime) Lead(ctx context.Context, id string) (domain.SessionRecord, bool, error) {
	r.leads.Add(1)
	if r.stage == "lead" && r.failed.Load() {
		return domain.SessionRecord{}, false, errors.New("lead lookup unavailable")
	}
	return r.fakeRuntime.Lead(ctx, id)
}
func (r *shutdownFailureRuntime) Stop(ctx context.Context, item domain.WorkQueueItem, generation int64) error {
	r.stops.Add(1)
	if r.stage == "stop" && r.failed.Load() {
		return errors.New("stop shutdown unavailable")
	}
	return r.fakeRuntime.Stop(ctx, item, generation)
}
func (r *shutdownFailureRuntime) Cancel(ctx context.Context, id string) error {
	r.cancellations.Add(1)
	if r.stage == "cancel" && r.failed.Load() {
		return errors.New("cancel shutdown unavailable")
	}
	return r.fakeRuntime.Cancel(ctx, id)
}

type shutdownSweep struct{ sequence, writes, leads, stops, cancellations int64 }
type shutdownObservedStore struct {
	Store
	runtime          *shutdownFailureRuntime
	writes, sequence atomic.Int64
	wake             func()
	sweeps           chan shutdownSweep
}

func (s *shutdownObservedStore) UpdateWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) error {
	if err := s.Store.UpdateWorkQueueItem(ctx, item); err != nil {
		return err
	}
	s.writes.Add(1)
	// Model the daemon's CDC wake; Start also wakes itself after a changed pass.
	s.wake()
	return nil
}
func (s *shutdownObservedStore) ClaimWorkQueueItem(ctx context.Context, project domain.ProjectID, attempt, dispatch string, now time.Time) (domain.WorkQueueItem, bool, error) {
	item, claimed, err := s.Store.ClaimWorkQueueItem(ctx, project, attempt, dispatch, now)
	if err == nil {
		snapshot := shutdownSweep{s.sequence.Add(1), s.writes.Load(), s.runtime.leads.Load(), s.runtime.stops.Load(), s.runtime.cancellations.Load()}
		select {
		case s.sweeps <- snapshot:
		default:
		}
	}
	return item, claimed, err
}

func TestCancellationFailureSchedulerLoopIsBounded(t *testing.T) {
	for _, stage := range []string{"lead", "stop", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			s, st, base := fixture(t)
			var clock atomic.Int64
			clock.Store(time.Now().UnixNano())
			s.d.Now = func() time.Time { return time.Unix(0, clock.Load()).UTC() }
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			item := add(t, s, "cancel-failure", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 3)
			item = read(t, s, item.ID)
			if _, err := s.Launch(t.Context(), item.ID, item.Attempt, "orchestrator"); err != nil {
				t.Fatal(err)
			}
			item = read(t, s, item.ID)
			lead := item.LeadSessionID
			if err := s.Cancel(t.Context(), "p", item.ID, item.Revision); err != nil {
				t.Fatal(err)
			}
			rt := &shutdownFailureRuntime{fakeRuntime: base, stage: stage}
			rt.failed.Store(true)
			observed := &shutdownObservedStore{Store: st, runtime: rt, wake: s.Wake, sweeps: make(chan shutdownSweep, 64)}
			s.d.Store, s.d.Runtime = observed, rt
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			done := s.Start(ctx)
			defer func() { cancel(); <-done }()
			nextSweep := func(after int64) shutdownSweep {
				for {
					select {
					case v := <-observed.sweeps:
						if v.sequence > after {
							return v
						}
					case <-ctx.Done():
						t.Fatal("scheduler did not finish a pass", ctx.Err())
						return shutdownSweep{}
					}
				}
			}
			var settled shutdownSweep
			for attempt := int64(1); attempt <= runtimeRetryLimit; attempt++ {
				if attempt > 1 {
					clock.Add(int64(time.Duration(attempt-1) * 30 * time.Second))
					s.Wake()
				}
				for {
					settled = nextSweep(settled.sequence)
					if settled.writes >= attempt {
						break
					}
				}
				if settled.writes != attempt || settled.leads != attempt {
					t.Fatal("scheduler retried without its controlled delay", settled)
				}
				settled = nextSweep(settled.sequence)
				if settled.writes != attempt || settled.leads != attempt {
					t.Fatal("changed/CDC wake bypassed retry delay or cap", settled)
				}
			}
			blocked := read(t, s, item.ID)
			if blocked.State != "in_progress" || !blocked.CancelRequested || blocked.LeadSessionID != lead || !strings.HasPrefix(blocked.Error, manualInterventionPrefix) || blocked.RuntimeFailures != runtimeRetryLimit {
				t.Fatal("failed cancellation lost ownership or manual escalation", blocked)
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			clock.Add(int64(time.Hour))
			for range 8 {
				after := observed.sequence.Load()
				s.Wake()
				settled = nextSweep(after)
				if settled.writes != runtimeRetryLimit || settled.leads != runtimeRetryLimit {
					t.Fatal("exhausted cancellation kept calling or saving", settled)
				}
			}
			if current := read(t, s, item.ID); current.Revision != blocked.Revision {
				t.Fatal("exhausted cancellation churned revisions", current)
			}
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
				t.Fatal("exhausted cancellation churned CDC", seq, after, err)
			}
			page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
			if err != nil || len(page.Notifications) != 1 || page.Notifications[0].Type != domain.NotificationWorkQueueFailed {
				t.Fatal("cancellation manual notice missing or duplicated", page, err)
			}
			rt.failed.Store(false)
			if err := s.Retry(t.Context(), "p", item.ID, blocked.Revision); err != nil {
				t.Fatal("explicit cleanup retry failed", err)
			}
			for {
				settled = nextSweep(settled.sequence)
				current := read(t, s, item.ID)
				if current.State == "completed" {
					if current.Outcome != "cancelled" || !current.CancelRequested || current.RuntimeFailures != 0 {
						t.Fatal("retry restarted work instead of completing cancellation", current)
					}
					break
				}
			}
			cancel()
			<-done
			if base.resumes != 0 || len(base.notices) != 0 || base.messages != 0 {
				t.Fatal("cancellation failure delegated or resumed work", base.resumes, base.notices)
			}
		})
	}
}

func TestStoppedQueueShutdownErrorsAreVisibleAndBounded(t *testing.T) {
	for _, stage := range []string{"lead", "stop", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			s, st, base := fixture(t)
			now := time.Now().UTC()
			s.d.Now = func() time.Time { return now }
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			item := add(t, s, "stopped-error", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 3)
			item = read(t, s, item.ID)
			if _, err := s.Launch(t.Context(), item.ID, item.Attempt, "orchestrator"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			if stage == "cancel" {
				item = read(t, s, item.ID)
				if err := s.Cancel(t.Context(), "p", item.ID, item.Revision); err != nil {
					t.Fatal(err)
				}
			}
			rt := &shutdownFailureRuntime{fakeRuntime: base, stage: stage}
			rt.failed.Store(true)
			s.d.Runtime = rt
			for attempt := int64(1); attempt <= runtimeRetryLimit; attempt++ {
				if attempt > 1 {
					now = now.Add(time.Duration(attempt-1) * 30 * time.Second)
				}
				sweep(t, s, 1)
				current := read(t, s, item.ID)
				if current.Phase != "stopping" || current.RuntimeFailures != attempt || !strings.Contains(current.Error, "unavailable") {
					t.Fatal("shutdown error was discarded", current)
				}
				revision := current.Revision
				calls := rt.leads.Load()
				sweep(t, s, 5)
				if read(t, s, item.ID).Revision != revision || rt.leads.Load() != calls {
					t.Fatal("stopped queue ignored shutdown retry delay/cap")
				}
			}
			s = New(s.d)
			now = now.Add(time.Hour)
			sweep(t, s, 3)
			current := read(t, s, item.ID)
			if rt.leads.Load() != runtimeRetryLimit || !strings.HasPrefix(current.Error, manualInterventionPrefix) || view(t, s).Queue.Running {
				t.Fatal("shutdown exhaustion was not durable", current)
			}
			start(t, s)
			sweep(t, s, 3)
			if rt.leads.Load() != runtimeRetryLimit || read(t, s, item.ID).Revision != current.Revision {
				t.Fatal("Start bypassed exhausted shutdown recovery")
			}
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
			if err != nil || len(page.Notifications) != 1 || page.Notifications[0].Body != current.Error {
				t.Fatal("stopped shutdown failure has no human visibility", page, err)
			}
			rt.failed.Store(false)
			if err := s.Retry(t.Context(), "p", item.ID, current.Revision); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 2)
			current = read(t, s, item.ID)
			if current.RuntimeFailures != 0 || current.Error != "" || view(t, s).Queue.Running || base.resumes != 0 {
				t.Fatal("shutdown recovery restarted the queue or retained stale error", current)
			}
			if stage == "cancel" && current.Outcome != "cancelled" || stage != "cancel" && current.Phase != "paused" {
				t.Fatal("shutdown recovery lost its intent", current)
			}
		})
	}
}

func TestIntentionalCancellationDoesNotBecomeAnApplicationFailure(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "stopped", true: "running"}[running], func(t *testing.T) {
			s, st, _ := fixture(t)
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			item := add(t, s, "intentional-cancel", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 3)
			item = read(t, s, item.ID)
			if _, err := s.Launch(t.Context(), item.ID, item.Attempt, "orchestrator"); err != nil {
				t.Fatal(err)
			}
			if !running {
				if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
					t.Fatal(err)
				}
			}
			item = read(t, s, item.ID)
			if err := s.Cancel(t.Context(), "p", item.ID, item.Revision); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 2)
			item = read(t, s, item.ID)
			if item.Outcome != "cancelled" || item.Error != "" || item.RuntimeFailures != 0 {
				t.Fatal("intentional cancellation was flagged as a failure", item)
			}
			page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
			if err != nil || len(page.Notifications) != 0 {
				t.Fatal("intentional cancellation emitted a failure notice", page, err)
			}
		})
	}
}

package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
)

func TestStartupFailureNotificationPersistsAndDeduplicates(t *testing.T) {
	for _, stage := range []string{"orchestrator ended", "lead failed", "lead failed with session"} {
		t.Run(stage, func(t *testing.T) {
			s, st, rt := fixture(t)
			hub := notify.NewHub()
			events, unsubscribe := hub.Subscribe("")
			defer unsubscribe()
			s.d.Notifications = notify.New(notify.Deps{Store: st, Publisher: hub})
			i, err := s.Create(t.Context(), "p", ItemInput{ClientRequestID: "broken", Title: "Fix login", Prompt: "Implement login", LaneID: view(t, s).Lanes[0].ID})
			if err != nil {
				t.Fatal(err)
			}
			start(t, s)
			sweep(t, s, 3)
			i = read(t, s, i.ID)
			rt.work[i.DispatchID] = domain.CoordinationWork{ID: i.DispatchID, Phase: "finished", Outcome: "failed", ErrorMessage: "Provider unavailable"}
			if strings.HasPrefix(stage, "lead failed") {
				rt.work[domain.WorkQueueLeadRequestID(i.ID)] = domain.CoordinationWork{Phase: "finished", Outcome: "failed", ErrorMessage: "Worktree setup failed"}
			}
			if stage == "lead failed with session" {
				w := rt.work[domain.WorkQueueLeadRequestID(i.ID)]
				w.TargetSessionID = "partial-lead"
				rt.work[domain.WorkQueueLeadRequestID(i.ID)] = w
			}
			sweep(t, s, 1)
			page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListUnread})
			if err != nil || len(page.Notifications) != 1 || page.UnreadCount != 1 || page.UnresolvedCount != 0 {
				t.Fatalf("notification page = %+v, err=%v", page, err)
			}
			n := page.Notifications[0]
			if n.Type != domain.NotificationWorkQueueStartFailed || n.Title != "Work item failed to start: Fix login" || n.Body != read(t, s, i.ID).Error || n.ProjectID != "p" || n.SessionID != "" || n.Target.Kind != notificationsvc.TargetWorkQueue {
				t.Fatalf("notification = %+v", n)
			}
			select {
			case event := <-events:
				if event.Kind != domain.NotificationCreated || event.Record.ID != n.ID {
					t.Fatalf("event = %+v", event)
				}
			default:
				t.Fatal("no live notification")
			}
			if _, _, err := st.MarkNotificationRead(t.Context(), n.ID); err != nil {
				t.Fatal(err)
			}
			sweep(t, New(s.d), 3)
			if count, err := st.CountUnreadNotifications(t.Context()); err != nil || count != 0 {
				t.Fatalf("acknowledged failure re-raised: %d, %v", count, err)
			}
			if _, _, err := st.DeleteNotification(t.Context(), n.ID); err != nil {
				t.Fatal(err)
			}
			sweep(t, New(s.d), 3)
			rows, err := st.ListNotifications(t.Context(), domain.NotificationListAll, time.Time{}, "", 100)
			if err != nil || len(rows) != 0 {
				t.Fatalf("dismissed failure reappeared: %+v, %v", rows, err)
			}
			select {
			case event := <-events:
				t.Fatalf("duplicate live event: %+v", event)
			default:
			}
			if stage == "orchestrator ended" {
				failed := read(t, s, i.ID)
				if err := s.Retry(t.Context(), "p", i.ID, failed.Revision); err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 3)
				retry := read(t, s, i.ID)
				rt.work[retry.DispatchID] = domain.CoordinationWork{Phase: "finished", Outcome: "failed", ErrorMessage: "Second failure"}
				sweep(t, s, 1)
				if count, err := st.CountUnreadNotifications(t.Context()); err != nil || count != 1 {
					t.Fatalf("new attempt did not notify: %d, %v", count, err)
				}
			}
		})
	}
}

type failingNotificationSink struct {
	next    error
	intents []ports.NotificationIntent
}

func (n *failingNotificationSink) Notify(_ context.Context, i ports.NotificationIntent) error {
	if n.next != nil {
		err := n.next
		n.next = nil
		return err
	}
	n.intents = append(n.intents, i)
	return nil
}

func TestStartupNotificationRecoversAfterDeliveryFailure(t *testing.T) {
	s, _, rt := fixture(t)
	sink := &failingNotificationSink{next: errors.New("notification store unavailable")}
	s.d.Notifications = sink
	i := add(t, s, "broken", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	rt.work[i.DispatchID] = domain.CoordinationWork{Phase: "finished", Outcome: "failed"}
	sweep(t, s, 1)
	if len(sink.intents) != 0 || read(t, s, i.ID).Error == "" {
		t.Fatal("failure fact was not saved independently of delivery")
	}
	sweep(t, New(s.d), 1)
	if len(sink.intents) != 1 || sink.intents[0].WorkItemLabel != "Implement broken" {
		t.Fatalf("failed delivery was not recovered with prompt fallback: %+v", sink.intents)
	}
}

type failingStartupRuntime struct {
	*fakeRuntime
	err           error
	beforeFailure func()
}

func (r failingStartupRuntime) Orchestrator(context.Context, domain.ProjectID) (domain.SessionID, error) {
	if r.beforeFailure != nil {
		r.beforeFailure()
	}
	return "", r.err
}

func TestStartupPreparationErrorsNotifyExceptRecoveryAndStoppedWork(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		stop bool
		want int
	}{
		{"failed", errors.New("Harness not installed"), false, 0},
		{"recovering", errRecoveryPending, false, 0},
		{"conflict", domain.ErrWorkQueueConflict, false, 0},
		{"stopped", errors.New("Harness not installed"), true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, rt := fixture(t)
			sink := &failingNotificationSink{}
			s.d.Notifications = sink
			item := add(t, s, "broken", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 1)
			broken := failingStartupRuntime{fakeRuntime: rt, err: tc.err}
			if tc.stop {
				broken.beforeFailure = func() {
					if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
						t.Fatal(err)
					}
				}
			}
			s.d.Runtime = broken
			var wantErr error
			if errors.Is(tc.err, errRecoveryPending) || errors.Is(tc.err, domain.ErrWorkQueueConflict) {
				wantErr = tc.err
			}
			if _, err := s.Reconcile(t.Context(), "p"); !errors.Is(err, wantErr) {
				t.Fatal(err)
			}
			if tc.stop {
				current := read(t, s, item.ID)
				if current.Error != "" || current.RuntimeFailures != 0 {
					t.Fatal("stale startup error survived Stop", current)
				}
			}
			if len(sink.intents) != tc.want {
				t.Fatalf("notifications = %+v", sink.intents)
			}
		})
	}
}

func TestSuccessfulStartupDoesNotNotify(t *testing.T) {
	s, _, _ := fixture(t)
	sink := &failingNotificationSink{}
	s.d.Notifications = sink
	i := add(t, s, "working", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	if _, err := s.Launch(t.Context(), i.ID, i.Attempt, i.OrchestratorID); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 3)
	if len(sink.intents) != 0 {
		t.Fatalf("success notified: %+v", sink.intents)
	}
	if strings.Contains(read(t, s, i.ID).Error, "startup") {
		t.Fatal("unexpected startup failure")
	}
}

func TestStartupFailureRetainsDiscoveredLead(t *testing.T) {
	s, _, rt := fixture(t)
	i := add(t, s, "broken", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	rt.leads[i.ID] = domain.SessionRecord{ID: "partial-lead"}
	rt.work[domain.WorkQueueLeadRequestID(i.ID)] = domain.CoordinationWork{Phase: "finished", Outcome: "failed", ErrorMessage: "Provider failed before accepting the request"}
	sweep(t, s, 2)
	failed := read(t, s, i.ID)
	if failed.Phase != "blocked" || failed.LeadSessionID != "partial-lead" {
		t.Fatalf("startup failure lost the discovered lead: %+v", failed)
	}
}

func TestLaunchReceiptCreatesOnlyStartupFailureNotification(t *testing.T) {
	for _, tc := range []struct {
		name, phase, outcome string
		failed               bool
	}{
		{"accepted", "running", "", false},
		{"completed", "finished", "completed", false},
		{"failed with session", "finished", "failed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, st, rt := fixture(t)
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			i := add(t, s, "first-prompt", view(t, s).Lanes[0].ID)
			start(t, s)
			sweep(t, s, 3)
			i = read(t, s, i.ID)
			rt.leads[i.ID] = domain.SessionRecord{ID: "created-lead", ClientRequestCommitted: true}
			rt.work[domain.WorkQueueLeadRequestID(i.ID)] = domain.CoordinationWork{
				ID: domain.WorkQueueLeadRequestID(i.ID), Phase: tc.phase, Outcome: tc.outcome,
				TargetSessionID: "created-lead", ErrorMessage: "First prompt rejected",
			}
			launched, err := s.Launch(t.Context(), i.ID, i.Attempt, i.OrchestratorID)
			if err != nil {
				t.Fatal(err)
			}
			if launched.LeadSessionID != "created-lead" {
				t.Fatalf("launch lost its session: %+v", launched)
			}
			wantCount := 0
			if tc.failed {
				wantCount = 1
				if launched.Phase != "blocked" || launched.Error != "Task startup failed: First prompt rejected" {
					t.Fatalf("failed receipt was accepted: %+v", launched)
				}
			} else if launched.Phase != "running" || !launched.DispatchAccepted || launched.Error != "" {
				t.Fatalf("successful receipt was not accepted: %+v", launched)
			}
			notifications := notificationsvc.New(notificationsvc.Deps{Store: st})
			assertNotifications := func() {
				t.Helper()
				page, err := notifications.List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
				if err != nil || len(page.Notifications) != wantCount || page.UnreadCount != wantCount {
					t.Fatalf("notifications = %+v, err=%v, want %d", page, err, wantCount)
				}
				if tc.failed {
					n := page.Notifications[0]
					if n.Type != domain.NotificationWorkQueueStartFailed || n.Body != launched.Error || n.ProjectID != "p" || n.Target.Kind != notificationsvc.TargetWorkQueue || n.Target.SessionID != "" {
						t.Fatalf("startup notification or queue target = %+v", n)
					}
				}
			}
			assertNotifications()
			sweep(t, s, 3)
			sweep(t, New(s.d), 2)
			assertNotifications()
		})
	}
}

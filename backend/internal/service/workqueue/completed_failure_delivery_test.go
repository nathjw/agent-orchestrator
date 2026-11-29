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
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestCompletedFollowupHumanNoticeRecoversAndKeepsFailureIdentity(t *testing.T) {
	s, st, base, item := followupFixture(t)
	lead, _, err := st.GetSession(t.Context(), item.LeadSessionID)
	if err != nil {
		t.Fatal(err)
	}
	lead.Activity.State = domain.ActivityActive
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	sink := &failingNotificationSink{next: errors.New("notification store unavailable")}
	s.d.Notifications = sink
	s.d.Runtime = &failingFollowupRuntime{fakeRuntime: base, owner: item.ID, operation: "stop", failure: errors.New("owned controller unavailable")}
	if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
		t.Fatal(err)
	}
	sweep(t, s, 1)
	if len(sink.intents) != 0 || !strings.HasPrefix(read(t, s, item.ID).Error, manualInterventionPrefix) {
		t.Fatal("failure fact depended on notice delivery")
	}
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	s = New(s.d)
	sweep(t, s, 2)
	list := func() []notificationsvc.Notification {
		t.Helper()
		page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
		if err != nil {
			t.Fatal(err)
		}
		return page.Notifications
	}
	notices := list()
	if len(notices) != 1 || notices[0].Type != domain.NotificationWorkQueueFailed || notices[0].Target.Kind != notificationsvc.TargetWorkQueue {
		t.Fatal("completed manual failure missing from human inbox", notices)
	}
	first := notices[0]
	if _, _, err := st.MarkNotificationRead(t.Context(), first.ID); err != nil {
		t.Fatal(err)
	}
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sweep(t, New(s.d), 3)
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq {
		t.Fatal("unchanged notice churned CDC", seq, after, err)
	}
	current := read(t, s, item.ID)
	if err := s.Cancel(t.Context(), "p", item.ID, current.Revision); err != nil {
		t.Fatal(err)
	}
	current = read(t, s, item.ID)
	s.notifyManualIntervention(t.Context(), current)
	if len(list()) != 1 {
		t.Fatal("cancellation intent changed an existing failure's notice identity")
	}
	// Rearming failed cleanup must give even the same bounded diagnostic a new
	// durable identity; another restart must not emit it twice.
	current.RuntimeFailures = 1
	if changed, err := st.SetWorkQueueFollowupError(t.Context(), current, current.Error, time.Now()); err != nil || !changed {
		t.Fatal(changed, err)
	}
	current = read(t, s, item.ID)
	s.notifyManualIntervention(t.Context(), current)
	s.notifyManualIntervention(t.Context(), current)
	notices = list()
	if len(notices) != 2 || notices[0].SourceKey == notices[1].SourceKey {
		t.Fatal("later cleanup failure was hidden by an older notice", first, notices)
	}
}

type followupAdmissionRaceStore struct {
	*sqlite.Store
	beforeSave func()
}

func (st *followupAdmissionRaceStore) SetWorkQueueFollowupError(ctx context.Context, item domain.WorkQueueItem, message string, now time.Time) (bool, error) {
	if hook := st.beforeSave; hook != nil {
		st.beforeSave = nil
		hook()
	}
	return st.Store.SetWorkQueueFollowupError(ctx, item, message, now)
}
func TestCompletedFollowupStaleFenceDoesNotRetireFailure(t *testing.T) {
	s, st, _, item := followupFixture(t)
	followupPR(t, st, item, 2)
	work := domain.CoordinationWork{ID: "admission-race-failure", RequestHash: "race", CallerSessionID: item.OrchestratorID, TargetSessionID: item.LeadSessionID, Operation: "send", PayloadJSON: "{}", CreatedAt: time.Now()}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), work); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), work.ID, "failed", "", "provider refused", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := st.SetCoordinationWakeState(t.Context(), work.ID, "pending", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	work, _, _ = st.GetCoordinationWork(t.Context(), work.ID)
	race := &followupAdmissionRaceStore{Store: st, beforeSave: func() {
		if admitted, err := st.ReopenWorkQueueItemForPR(t.Context(), item, view(t, s).Queue.Generation, time.Now()); err != nil || !admitted {
			t.Fatal("concurrent cycle not admitted", admitted, err)
		}
	}}
	s.d.Store = race
	if held, err := s.HoldWork(t.Context(), work); err != nil || !held {
		t.Fatal(held, err)
	}
	saved, _, err := st.GetCoordinationWork(t.Context(), work.ID)
	if err != nil || saved.WakeState != "pending" || saved.WakeError != "" || read(t, s, item.ID).State != "in_progress" {
		t.Fatal("stale fence retired the only observable failure", saved, err)
	}
	if held, err := s.HoldWork(t.Context(), saved); err != nil || !held {
		t.Fatal(held, err)
	}
	if current := read(t, s, item.ID); !strings.HasPrefix(current.Error, manualInterventionPrefix) || current.Phase != "blocked" {
		t.Fatal("fresh state did not fence the admitted cycle", current)
	}
	saved, _, err = st.GetCoordinationWork(t.Context(), work.ID)
	if err != nil || saved.WakeState != "unavailable" || saved.WakeError != "Failure escalated for manual intervention" || saved.Outcome != "failed" {
		t.Fatal("durable fence did not retire the unchanged outcome", saved, err)
	}
}

type rejectedCompletedResume struct {
	failure error
	calls   int
}

func (m *rejectedCompletedResume) Submit(context.Context, domain.SessionID, string, string, domain.SessionID, *domain.MessageMetadata) error {
	m.calls++
	return m.failure
}
func (*rejectedCompletedResume) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	return "", errors.New("unexpected steer")
}

func TestCompletedFollowupObservesCallbackFreeResumeFailure(t *testing.T) {
	for _, test := range []struct {
		name    string
		failure error
		cancel  bool
	}{{"failed", errors.New("provider refused resume"), false}, {"delivery_unknown", coordination.ErrDeliveryUncertain, false}, {"failed", errors.New("provider refused resume"), true}, {"delivery_unknown", coordination.ErrDeliveryUncertain, true}} {
		t.Run(fmt.Sprintf("%s/cancel=%t", test.name, test.cancel), func(t *testing.T) {
			s, st, base, item := followupFixture(t, func(v *domain.WorkQueueSettings) { v.Mode = domain.SessionModeTUI })
			if err := st.SetCoordinationWakeState(t.Context(), domain.WorkQueueLeadRequestID(item.ID), "unavailable", "Fixture completed delivery", time.Now()); err != nil {
				t.Fatal(err)
			}
			lead, _, err := st.GetSession(t.Context(), item.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			lead.Activity.State = domain.ActivityActive
			lead.Metadata.RuntimeLaunchID = "completed-resume-launch"
			if err := st.UpdateSession(t.Context(), lead); err != nil {
				t.Fatal(err)
			}
			messenger := &rejectedCompletedResume{failure: test.failure}
			coordinator := coordination.New(coordination.Deps{Store: st, Messenger: messenger, HoldWork: s.HoldWork, NativeSupported: func(domain.AgentHarness) bool { return true }})
			sessions := &followupSessions{store: st, caller: item.OrchestratorID, lead: item.LeadSessionID}
			actualRuntime := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordinator}
			s.d.Runtime = &followupRuntime{fakeRuntime: base, real: actualRuntime}
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			if _, err := s.SetRunning(t.Context(), "p", view(t, s).Queue.Revision, false); err != nil {
				t.Fatal(err)
			}
			sweep(t, s, 1)
			start(t, s)
			sweep(t, s, 1)
			if _, paused, err := st.GetWorkQueuePause(t.Context(), item.ID); err != nil || paused {
				t.Fatal("real Resume did not consume the capture", paused, err)
			}
			lead, _, err = st.GetSession(t.Context(), item.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			applied, err := st.UpdateSessionFromActivitySignalAndRecordCoordination(t.Context(), lead, lead.Revision, "", ports.ActivitySignal{Event: "session-start", CoordinationProtocol: 1, Timestamp: time.Now()})
			if err != nil || !applied {
				t.Fatal("native protocol fixture not ready", applied, err)
			}
			pending, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
			if err != nil || len(pending) != 1 || !strings.HasPrefix(pending[0].ID, "queue-resume-") {
				t.Fatal("real Resume did not reserve its internal input", pending, err)
			}
			if err := coordinator.Process(t.Context(), pending[0].ID); err != nil {
				t.Fatal(err)
			}
			receipt, _, err := st.GetCoordinationWork(t.Context(), pending[0].ID)
			if err != nil || receipt.Phase != "finished" || receipt.Outcome != test.name || messenger.calls != 1 {
				t.Fatal("actual delivery did not finish as expected", receipt, messenger.calls, err)
			}
			if pending, err := st.ListOutstandingCoordinationWork(t.Context(), 100); err != nil || len(pending) != 0 {
				t.Fatal("callback-free receipt stayed in coordination recovery", pending, err)
			}
			lead, _, err = st.GetSession(t.Context(), item.LeadSessionID)
			if err != nil {
				t.Fatal(err)
			}
			lead.Activity.State = domain.ActivityExited
			if err := st.UpdateSession(t.Context(), lead); err != nil {
				t.Fatal(err)
			}
			if read(t, s, item.ID).Error != "" {
				t.Fatal("test bypassed discovery through HoldWork")
			}
			if test.cancel {
				current := read(t, s, item.ID)
				if err := s.Cancel(t.Context(), "p", item.ID, current.Revision); err != nil {
					t.Fatal(err)
				}
			}

			s = New(s.d)
			sweep(t, s, 1)
			fenced := read(t, s, item.ID)
			if !strings.HasPrefix(fenced.Error, manualInterventionPrefix) || fenced.State != "completed" || fenced.Outcome != "completed" || !fenced.CompletedAt.Equal(*item.CompletedAt) {
				t.Fatal("completed internal failure vanished", fenced)
			}

			if test.cancel {
				pause, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
				if err != nil || !found || !pause.Cancelled {
					t.Fatal("observing input failure swallowed explicit cancellation", pause, err)
				}
			}
			seq, err := st.LatestSeq(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			sweep(t, New(s.d), 3)
			if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || messenger.calls != 1 {
				t.Fatal("failed internal input replayed/churned", seq, after, messenger.calls, err)
			}
		})
	}
}

func TestCompletedFollowupRecoveryWaitDoesNotNotifyHuman(t *testing.T) {
	for _, failure := range []error{errRecoveryPending, domain.ErrWorkQueueConflict} {
		t.Run(failure.Error(), func(t *testing.T) {
			s, st, base, item := followupFixture(t)
			s.d.Notifications = notify.New(notify.Deps{Store: st})
			if err := st.SaveWorkQueuePause(t.Context(), item.ID, view(t, s).Queue.Generation, domain.WorkQueuePause{Stopped: true}); err != nil {
				t.Fatal(err)
			}
			s.d.Runtime = &failingFollowupRuntime{fakeRuntime: base, owner: item.ID, operation: "resume", failure: failure}
			sweep(t, s, 3)
			page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
			if err != nil || len(page.Notifications) != 0 || read(t, s, item.ID).Error != "" {
				t.Fatal("expected recovery wait became a human failure", page, err)
			}
		})
	}
}

package workqueue

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

func TestPartialActiveResumeRetainsOwnersAcrossSecondStop(t *testing.T) {
	for _, failure := range []error{errRecoveryPending, errors.New("second controller failed")} {
		for _, restart := range []bool{false, true} {
			name := failure.Error()
			if restart {
				name += "/restart"
			}
			t.Run(name, func(t *testing.T) {
				s, st, base, _, _, orch := stateNoticeFixture(t)
				start(t, s)
				item := stateNoticeTask(t, s, st, base, orch)
				rows, err := st.ListSessions(t.Context(), "p")
				if err != nil {
					t.Fatal(err)
				}
				delivery := &followupDelivery{store: st, human: true}
				for _, rec := range rows {
					if rec.ID != item.LeadSessionID && rec.TaskParentID != item.LeadSessionID {
						continue
					}
					conv, err := st.CreateConversation(t.Context(), "partial-"+string(rec.ID), domain.ConversationScopeSession, "p", rec.ID, time.Now())
					if err != nil {
						t.Fatal(err)
					}
					if err := st.ClaimChatControllerGeneration(t.Context(), rec.ID, "followup-generation"); err != nil {
						t.Fatal(err)
					}
					delivery.conversation = conv.ID
					if err := delivery.Submit(t.Context(), rec.ID, "Continue the saved assignment", "active-"+string(rec.ID), "", nil); err != nil {
						t.Fatal(err)
					}
				}
				sessions := &partialFollowupSessions{followupSessions: &followupSessions{store: st, caller: orch, lead: item.LeadSessionID}, failure: failure, blocked: true, item: item.ID}
				runtime := SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st, HoldWork: s.HoldWork})}
				s.d.Runtime = &followupRuntime{fakeRuntime: base.fakeRuntime, real: runtime}
				stopQueue(t, s)
				sweep(t, s, 1)
				captured, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
				if err != nil || !found || !captured.Stopped || len(captured.Agents) != 2 || len(captured.Active) != 2 {
					t.Fatal("initial stop did not retain both assignments", captured, err)
				}
				start(t, s)
				sweep(t, s, 1) // Restore one controller; the other remains exited.
				partial, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
				if err != nil || !found || partial.Stopped || len(sessions.resumed) != 1 || read(t, s, item.ID).Phase != "paused" {
					t.Fatal("fixture did not partially restore a paused active item", partial, sessions.resumed, err)
				}
				if sessions.stoppedAtResume {
					t.Fatal("restoration retained stale shutdown proof")
				}
				stopQueue(t, s)
				if view(t, s).Queue.Generation == captured.Generation {
					t.Fatal("second Stop did not advance intent")
				}
				if restart {
					s = New(s.d)
					if err := s.Recover(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
				sweep(t, s, 2)
				stopped, found, err := st.GetWorkQueuePause(t.Context(), item.ID)
				if err != nil || !found || !stopped.Stopped || stopped.Generation != captured.Generation || !reflect.DeepEqual(stopped.Agents, captured.Agents) || !reflect.DeepEqual(stopped.Active, captured.Active) {
					t.Errorf("second stop replaced the retained owners/assignments: captured=%+v stopped=%+v err=%v", captured, stopped, err)
				}
				if sessions.stops != 2 {
					t.Fatal("second stop did not confirm shutdown exactly once", sessions.stops)
				}
				sessions.blocked = false
				start(t, s)
				sweep(t, s, 1)
				if got := read(t, s, item.ID); got.State != "in_progress" || got.Phase != "running" || len(sessions.resumed) != 3 {
					t.Errorf("Start did not restore both original controllers: item=%+v resumed=%v", got, sessions.resumed)
				}
				requests, err := st.ListWorkQueueOwnedRequests(t.Context(), item.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, id := range captured.Active {
					rec, _, err := st.GetSession(t.Context(), id)
					if err != nil || rec.Activity.State == domain.ActivityExited {
						t.Errorf("original owner %s was not restored: %+v %v", id, rec.Activity, err)
					}
					continuations := 0
					for _, request := range requests {
						if request.TargetSessionID == id && strings.HasPrefix(request.ID, "queue-resume-") {
							continuations++
						}
					}
					if continuations != 1 {
						t.Errorf("owner %s has %d saved-assignment continuations, want 1", id, continuations)
					}
				}
				if _, found, err := st.GetWorkQueuePause(t.Context(), item.ID); err != nil || found {
					t.Fatal("successful restoration retained the pause", found, err)
				}
			})
		}
	}
}

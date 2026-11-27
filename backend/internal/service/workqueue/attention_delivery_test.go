package workqueue

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	notificationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/notification"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type attentionDelivery struct {
	store        *sqlite.Store
	conversation string
	calls        int
}

func (m *attentionDelivery) Submit(ctx context.Context, target domain.SessionID, text, key string, _ domain.SessionID) error {
	m.calls++
	now := time.Now().UTC()
	if _, err := m.store.AppendUserMessage(ctx, m.conversation, target, "attention-generation", domain.ConversationMessage{
		ID: "attention-message", Text: text, ClientMessageID: key, Origin: domain.MessageOriginAutomation,
	}, "attention-turn", now); err != nil {
		return err
	}
	return m.store.BindTurnToProvider(ctx, "attention-turn", "attention-provider-turn", now)
}

func (*attentionDelivery) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool) (string, error) {
	return "", errors.New("unexpected attention steer")
}

func attentionDeliveryFixture(t *testing.T) (*Service, *sqlite.Store, *SessionRuntime, *coordination.Service, *attentionDelivery, domain.WorkQueueItem) {
	t.Helper()
	s, st, _ := fixture(t)
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	i := add(t, s, "attention-delivery", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	now := time.Now().UTC()
	orchestrator, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator,
		Harness: domain.HarnessFake, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker,
		Harness: domain.HarnessFake, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle},
		ClientRequestID: domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(i.ID)), ClientRequestHash: "lead", ClientRequestCommitted: true,
		CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := st.CreateConversation(t.Context(), "attention-conversation", domain.ConversationScopeSession, "p", orchestrator.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimChatControllerGeneration(t.Context(), orchestrator.ID, "attention-generation"); err != nil {
		t.Fatal(err)
	}
	i.Phase, i.Error, i.LeadSessionID, i.OrchestratorID = "blocked", missingPRAttention, lead.ID, orchestrator.ID
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	root := domain.CoordinationWork{ID: domain.WorkQueueLeadRequestID(i.ID), CallerSessionID: orchestrator.ID, TargetSessionID: lead.ID,
		Operation: "spawn", RequestHash: "root", PayloadJSON: "{}", WakeState: "unavailable", CreatedAt: now}
	if _, _, err := st.ReserveCoordinationWork(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if err := st.FinishCoordinationWork(t.Context(), root.ID, "completed", "assignment turn finished", "", now); err != nil {
		t.Fatal(err)
	}
	delivery := &attentionDelivery{store: st, conversation: conversation.ID}
	coordinator := coordination.New(coordination.Deps{Store: st, Messenger: delivery, HoldWork: s.HoldWork})
	rt := &SessionRuntime{Store: st, Coordination: coordinator, Sessions: readySessions{task: domain.Session{SessionRecord: lead, StatusReadiness: "ready"}}}
	s.d.Runtime = rt
	return s, st, rt, coordinator, delivery, read(t, s, i.ID)
}

func attentionReceipt(t *testing.T, st *sqlite.Store) domain.CoordinationWork {
	t.Helper()
	rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100)
	if err != nil || len(rows) != 1 || !strings.HasPrefix(rows[0].ID, "queue-attention-") {
		t.Fatal("expected one asynchronous attention receipt", rows, err)
	}
	return rows[0]
}

func TestAttentionReservationWaitsForActualDelivery(t *testing.T) {
	for _, completed := range []bool{false, true} {
		t.Run(map[bool]string{false: "accepted", true: "completed"}[completed], func(t *testing.T) {
			s, st, _, coordinator, delivery, i := attentionDeliveryFixture(t)
			i.RuntimeFailures, i.Error = 1, workflowAttentionPrefix+"Retrying workflow operation (1/3)"
			i.UpdatedAt = time.Now().UTC().Add(-time.Minute)
			if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
				t.Fatal(err)
			}
			for range 3 {
				if _, err := s.Reconcile(t.Context(), "p"); !errors.Is(err, errRecoveryPending) {
					t.Fatal("reservation was treated as delivery", err)
				}
			}
			pending := read(t, s, i.ID)
			if pending.RuntimeFailures != 1 || pending.Revision != i.Revision+1 || delivery.calls != 0 {
				t.Fatal("pending input reset recovery state or dispatched synchronously", pending, delivery.calls)
			}
			w := attentionReceipt(t, st)
			if begun, err := st.BeginCoordinationDispatch(t.Context(), w.ID, domain.SessionModeChat, "", time.Now()); err != nil || !begun {
				t.Fatal("could not reserve asynchronous dispatch", begun, err)
			}
			if _, err := s.Reconcile(t.Context(), "p"); !errors.Is(err, errRecoveryPending) || read(t, s, i.ID).RuntimeFailures != 1 {
				t.Fatal("unaccepted dispatch reset recovery state", err)
			}
			if err := coordinator.Process(t.Context(), w.ID); err != nil {
				t.Fatal(err)
			}
			if completed {
				if err := st.SettleTurn(t.Context(), delivery.conversation, "attention-provider-turn", domain.TurnStateCompleted, "", time.Now()); err != nil {
					t.Fatal(err)
				}
				if err := coordinator.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			sweep(t, s, 3)
			current := read(t, s, i.ID)
			if current.RuntimeFailures != 0 || current.Error != missingPRAttention || delivery.calls != 1 {
				t.Fatal("actual attention delivery did not recover exactly once", current, delivery.calls)
			}
			page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
			if err != nil || len(page.Notifications) != 0 {
				t.Fatal("normal attention delivery became an application failure", page, err)
			}
		})
	}
}

func TestAsynchronousAttentionFailureRequiresHuman(t *testing.T) {
	for _, outcome := range []domain.TurnState{domain.TurnStateFailed, domain.TurnStateRecovered} {
		for _, active := range []bool{false, true} {
			t.Run(string(outcome)+map[bool]string{false: "/idle", true: "/active"}[active], func(t *testing.T) {
				s, st, rt, coordinator, delivery, i := attentionDeliveryFixture(t)
				short := add(t, s, "attention", i.LaneID)
				if _, err := s.Reconcile(t.Context(), "p"); err != nil && !errors.Is(err, errRecoveryPending) {
					t.Fatal(err)
				}
				w := attentionReceipt(t, st)
				if err := coordinator.Process(t.Context(), w.ID); err != nil {
					t.Fatal(err)
				}
				if err := st.SettleTurn(t.Context(), delivery.conversation, "attention-provider-turn", outcome, "attention provider failed", time.Now()); err != nil {
					t.Fatal(err)
				}
				if err := coordinator.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
				if rows, err := st.ListOutstandingCoordinationWork(t.Context(), 100); err != nil || len(rows) != 0 {
					t.Fatal("finished callback-free input should no longer be outstanding", rows, err)
				}
				if rows, err := st.ListFailedWorkQueueAttention(t.Context(), short.ID); err != nil || len(rows) != 0 {
					t.Fatal("attention failure was attributed to an item with a shorter ID", rows, err)
				}
				if active {
					sessions := rt.Sessions.(readySessions)
					sessions.task.Activity.State = domain.ActivityActive
					rt.Sessions = sessions
				}
				// Replace the queue service after completion: recovery must use the
				// saved receipt, even though coordination no longer schedules it.
				s = New(s.d)
				sweep(t, s, 3)
				blocked := read(t, s, i.ID)
				if blocked.Phase != "blocked" || !strings.HasPrefix(blocked.Error, manualInterventionPrefix) || blocked.LeadSessionID != i.LeadSessionID {
					t.Fatal("asynchronous attention failure escaped the manual fence", blocked)
				}
				if _, err := s.Message(t.Context(), i.ID, i.OrchestratorID, "diagnose", "Investigate the application failure", "queue"); err == nil {
					t.Fatal("manual failure allowed diagnostic work")
				}
				seq, err := st.LatestSeq(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 8)
				if err := coordinator.RunOnce(t.Context()); err != nil {
					t.Fatal(err)
				}
				if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || read(t, s, i.ID).Revision != blocked.Revision || delivery.calls != 1 {
					t.Fatal("retired attention failure caused CDC churn or input replay", seq, after, err, delivery.calls)
				}
				page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
				if err != nil || len(page.Notifications) != 1 || page.Notifications[0].Type != domain.NotificationWorkQueueFailed {
					t.Fatal("manual failure notice missing or duplicated", page, err)
				}
				saved, found, err := st.GetCoordinationWork(t.Context(), w.ID)
				if err != nil || !found || saved.WakeState != "unavailable" || !strings.Contains(saved.WakeError, "manual intervention") || (outcome == domain.TurnStateRecovered && saved.Outcome != "delivery_unknown") {
					t.Fatal("uncertain receipt or callback retirement was lost", saved, err)
				}
				if outcome == domain.TurnStateFailed {
					if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); err != nil {
						t.Fatal(err)
					}
					rt.Sessions = &resumeSessions{}
					sweep(t, s, 1)
					if strings.HasPrefix(read(t, s, i.ID).Error, manualInterventionPrefix) || delivery.calls != 1 {
						t.Fatal("explicit Retry reprocessed the retired failure")
					}
				} else {
					if err := s.Retry(t.Context(), "p", i.ID, blocked.Revision); err == nil || read(t, s, i.ID).Revision != blocked.Revision {
						t.Fatal("Retry could replay uncertain attention", err)
					}
					if err := s.Cancel(t.Context(), "p", i.ID, blocked.Revision); err != nil {
						t.Fatal("uncertain attention prevented explicit cancellation", err)
					}
				}
			})
		}
	}
}

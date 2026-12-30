package workqueue

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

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

type attentionLaneRuntime struct {
	*fakeRuntime
	attention *SessionRuntime
	item      string
}

func (r attentionLaneRuntime) Progress(ctx context.Context, i domain.WorkQueueItem) (Progress, error) {
	if i.ID == r.item {
		return r.attention.Progress(ctx, i)
	}
	return r.fakeRuntime.Progress(ctx, i)
}

func (r attentionLaneRuntime) NotifyAttention(ctx context.Context, i domain.WorkQueueItem, p Progress) error {
	return r.attention.NotifyAttention(ctx, i, p)
}

type busyAttentionStore struct {
	*sqlite.Store
	orchestrator domain.SessionID
}

func (s busyAttentionStore) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	r, found, err := s.Store.GetSession(ctx, id)
	if id == s.orchestrator {
		r.Mode, r.Activity.State = domain.SessionModeTUI, domain.ActivityActive
	}
	return r, found, err
}

func TestPendingAttentionDoesNotBlockOtherLanes(t *testing.T) {
	for _, receipt := range []string{"reserve", "pending", "dispatching"} {
		for _, failures := range []int64{0, 1} {
			for _, action := range []string{"complete", "cancel"} {
				t.Run(fmt.Sprintf("%s/retries-%d/%s", receipt, failures, action), func(t *testing.T) {
					s, st, actual, coordinator, delivery, first := attentionDeliveryFixture(t)
					first.RuntimeFailures = failures
					if failures > 0 {
						first.Error = workflowAttentionPrefix + "Retrying workflow operation (1/3)"
					}
					first.UpdatedAt = time.Now().UTC().Add(-time.Minute)
					if err := st.UpdateWorkQueueItem(t.Context(), first); err != nil {
						t.Fatal(err)
					}
					first = read(t, s, first.ID)
					busy := coordination.New(coordination.Deps{Store: busyAttentionStore{st, first.OrchestratorID}, Messenger: delivery, HoldWork: s.HoldWork})
					actual.Coordination = busy
					if receipt != "reserve" {
						progress, err := actual.Progress(t.Context(), first)
						if err != nil {
							t.Fatal(err)
						}
						if err := actual.NotifyAttention(t.Context(), first, progress); !errors.Is(err, errRecoveryPending) {
							t.Fatal(err)
						}
						w := attentionReceipt(t, st)
						if receipt == "dispatching" {
							if begun, err := st.BeginCoordinationDispatch(t.Context(), w.ID, domain.SessionModeChat, "", time.Now()); err != nil || !begun {
								t.Fatal(begun, err)
							}
						}
					}
					base := &fakeRuntime{leads: map[string]domain.SessionRecord{first.ID: {ID: first.LeadSessionID, ClientRequestCommitted: true}}, ready: map[string]bool{}, work: map[string]domain.CoordinationWork{}}
					s.d.Runtime = attentionLaneRuntime{base, actual, first.ID}
					lane, err := s.AddLane(t.Context(), "p", "Other active lane")
					if err != nil {
						t.Fatal(err)
					}
					active := add(t, s, "later-active", lane.ID)
					if claimed, found, err := st.ClaimWorkQueueItem(t.Context(), "p", "other-attempt", "other-dispatch", time.Now()); err != nil || !found || claimed.ID != active.ID {
						t.Fatal("could not prepare later active item", claimed, found, err)
					}
					var receiptID string
					for round := range 3 {
						active = read(t, s, active.ID)
						active.Phase, active.LeadSessionID = "running", domain.SessionID("lead-"+active.ID)
						if err := st.UpdateWorkQueueItem(t.Context(), active); err != nil {
							t.Fatal(err)
						}
						base.leads[active.ID], base.ready[active.ID] = domain.SessionRecord{ID: active.LeadSessionID, ClientRequestCommitted: true}, true
						if action == "cancel" {
							active = read(t, s, active.ID)
							if err := s.Cancel(t.Context(), "p", active.ID, active.Revision); err != nil {
								t.Fatal(err)
							}
						}
						eligible, err := s.AddLane(t.Context(), "p", fmt.Sprintf("Eligible lane %d", round))
						if err != nil {
							t.Fatal(err)
						}
						next := add(t, s, fmt.Sprintf("eligible-%d", round), eligible.ID)
						if changed, err := s.Reconcile(t.Context(), "p"); err != nil || !changed {
							t.Fatal("attention wait stopped the project pass", changed, err)
						}
						if current := read(t, s, active.ID); current.State != "completed" || (action == "cancel" && current.Outcome != "cancelled") {
							t.Fatal("later lane did not reconcile", current)
						}
						if current := read(t, s, next.ID); current.State != "in_progress" || current.Phase != "starting" {
							t.Fatal("unrelated lane was not claimed", current)
						}
						if current := read(t, s, first.ID); current.Revision != first.Revision || current.RuntimeFailures != failures || current.Error != first.Error || view(t, s).Queue.Error != "" {
							t.Fatal("expected wait rewrote item recovery or project failure state", current)
						}
						w := attentionReceipt(t, st)
						if receiptID != "" && w.ID != receiptID {
							t.Fatal("wait replaced the saved attention receipt")
						}
						receiptID = w.ID
						if w.Phase == "pending" {
							if err := busy.Process(t.Context(), w.ID); err != nil {
								t.Fatal(err)
							}
						}
						if delivery.calls != 0 {
							t.Fatal("busy Terminal orchestrator received replayed input")
						}
						active = next
					}
					// Real acceptance still clears retry state, and a later terminal
					// failure still goes to the human without replaying the input.
					if err := coordinator.Process(t.Context(), receiptID); err != nil {
						t.Fatal(err)
					}
					sweep(t, s, 1)
					if current := read(t, s, first.ID); current.RuntimeFailures != 0 || current.Error != missingPRAttention || delivery.calls != 1 {
						t.Fatal("accepted input did not recover", current, delivery.calls)
					}
					if err := st.SettleTurn(t.Context(), delivery.conversation, "attention-provider-turn", domain.TurnStateFailed, "provider failed", time.Now()); err != nil {
						t.Fatal(err)
					}
					if err := coordinator.RunOnce(t.Context()); err != nil {
						t.Fatal(err)
					}
					sweep(t, s, 3)
					if current := read(t, s, first.ID); !strings.HasPrefix(current.Error, manualInterventionPrefix) || delivery.calls != 1 {
						t.Fatal("local wait handling lost terminal failure fencing", current, delivery.calls)
					}
					page, err := notificationsvc.New(notificationsvc.Deps{Store: st}).List(t.Context(), notificationsvc.ListFilter{Status: notificationsvc.ListAll})
					if err != nil || len(page.Notifications) != 1 {
						t.Fatal("terminal attention failure notice missing or duplicated", page, err)
					}
				})
			}
		}
	}
}

type failedAttentionClaimStore struct{ Store }

var errAttentionClaimStore = errors.New("project claim persistence unavailable")

func (failedAttentionClaimStore) ClaimWorkQueueItem(context.Context, domain.ProjectID, string, string, time.Time) (domain.WorkQueueItem, bool, error) {
	return domain.WorkQueueItem{}, false, errAttentionClaimStore
}

func TestPendingAttentionDoesNotHideProjectStoreFailure(t *testing.T) {
	s, _, _, _, _, _ := attentionDeliveryFixture(t)
	s.d.Store = failedAttentionClaimStore{s.d.Store}
	if _, err := s.Reconcile(t.Context(), "p"); !errors.Is(err, errAttentionClaimStore) {
		t.Fatal("attention wait masked the project persistence failure", err)
	}
}

func TestPendingAttentionPreservesRunningRetry(t *testing.T) {
	s, st, _, _, delivery, i := attentionDeliveryFixture(t)
	i.Phase, i.RuntimeFailures, i.Error = "running", 1, "Retrying workflow operation (1/3): progress temporarily unavailable"
	i.UpdatedAt = time.Now().UTC().Add(-time.Minute)
	if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
	i = read(t, s, i.ID)
	for pass := range 3 {
		if changed, err := s.Reconcile(t.Context(), "p"); err != nil || changed {
			t.Fatal("pending delivery became successful recovery", changed, err)
		}
		if current := read(t, s, i.ID); current.RuntimeFailures != 1 || current.Revision != i.Revision || current.Error != i.Error || current.Phase != i.Phase || delivery.calls != 0 {
			t.Fatal("pending input cleared a running item's retry budget", current)
		}
		if pass == 0 {
			w := attentionReceipt(t, st)
			if begun, err := st.BeginCoordinationDispatch(t.Context(), w.ID, domain.SessionModeChat, "", time.Now()); err != nil || !begun {
				t.Fatal(begun, err)
			}
		}
	}
}

func (m *attentionDelivery) Submit(ctx context.Context, target domain.SessionID, text, key string, _ domain.SessionID, metadata *domain.MessageMetadata) error {
	m.calls++
	now := time.Now().UTC()
	if _, err := m.store.AppendUserMessage(ctx, m.conversation, target, "attention-generation", domain.ConversationMessage{
		ID: "attention-message", Text: text, ClientMessageID: key, Origin: domain.MessageOriginAutomation,
	}, "attention-turn", now); err != nil {
		return err
	}
	return m.store.BindTurnToProvider(ctx, "attention-turn", "attention-provider-turn", now)
}

func (*attentionDelivery) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	return "", errors.New("unexpected attention steer")
}

func attentionDeliveryFixture(t *testing.T) (*Service, *sqlite.Store, *SessionRuntime, *coordination.Service, *attentionDelivery, domain.WorkQueueItem) {
	t.Helper()
	return attentionDeliveryFixtureWithMode(t, domain.SessionModeTUI)
}

func attentionDeliveryFixtureWithMode(t *testing.T, mode domain.SessionMode) (*Service, *sqlite.Store, *SessionRuntime, *coordination.Service, *attentionDelivery, domain.WorkQueueItem) {
	t.Helper()
	s, st, _ := fixture(t)
	s.d.Notifications = notify.New(notify.Deps{Store: st})
	i := add(t, s, "attention-delivery", view(t, s).Lanes[0].ID)
	start(t, s)
	sweep(t, s, 3)
	i = read(t, s, i.ID)
	now := time.Now().UTC()
	orchestrator, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator,
		Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, Mode: mode, Activity: domain.Activity{State: domain.ActivityIdle},
		ClientRequestID: domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(i.ID)), ClientRequestHash: "lead", ClientRequestCommitted: true,
		CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	if mode == domain.SessionModeChat {
		ctx := t.Context()
		conv, err := st.CreateConversation(ctx, "lead", domain.ConversationScopeSession, i.ProjectID, lead.ID, now)
		require.NoError(t, err)
		require.NoError(t, st.ClaimChatControllerGeneration(ctx, lead.ID, "generation"))
		_, err = st.AppendUserMessage(ctx, conv.ID, lead.ID, "generation", domain.ConversationMessage{ID: "prompt", Text: "work", Origin: domain.MessageOriginAutomation}, "turn", now)
		require.NoError(t, err)
		require.NoError(t, st.BindTurnToProvider(ctx, "turn", "provider", now))
		require.NoError(t, st.SettleTurn(ctx, conv.ID, "provider", domain.TurnStateCompleted, "", now))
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
	// This fixture isolates workflow attention/input delivery. Consume the
	// independent start notice through its existing fake runtime first.
	if err := s.reconcileStateNotice(t.Context(), "p"); err != nil {
		t.Fatal(err)
	}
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

func retireSupervisor(t *testing.T, st *sqlite.Store, id domain.SessionID) {
	t.Helper()
	rec, found, err := st.GetSession(t.Context(), id)
	require.NoError(t, err)
	require.True(t, found)
	rec.IsTerminated, rec.Activity.State = true, domain.ActivityExited
	require.NoError(t, st.UpdateSession(t.Context(), rec))
}

func createSupervisor(t *testing.T, st *sqlite.Store, project domain.ProjectID) domain.SessionID {
	t.Helper()
	now := time.Now().UTC()
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: project, Kind: domain.KindOrchestrator,
		Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	return rec.ID
}

func setConflict(rt *SessionRuntime) {
	task := rt.Sessions.(readySessions).task
	task.PRs = []domain.PRFacts{{URL: "pr", HeadSHA: "head", Mergeability: domain.MergeConflicting}}
	rt.Sessions = readySessions{task: task}
}

func startReplacementChat(t *testing.T, delivery *attentionDelivery, project domain.ProjectID) domain.SessionID {
	t.Helper()
	ctx, st := t.Context(), delivery.store
	next := createSupervisor(t, st, project)
	conv, err := st.CreateConversation(ctx, "replacement", domain.ConversationScopeSession, project, next, time.Now())
	require.NoError(t, err)
	delivery.conversation = conv.ID
	require.NoError(t, st.ClaimChatControllerGeneration(ctx, next, "attention-generation"))
	return next
}

func TestConflictAttentionFollowsReplacementOrchestrator(t *testing.T) {
	s, st, rt, coordinator, delivery, item := attentionDeliveryFixtureWithMode(t, domain.SessionModeChat)
	ctx := t.Context()
	setConflict(rt)
	original, err := rt.Progress(ctx, item)
	require.NoError(t, err)
	require.Equal(t, "needs_attention", original.State)
	require.ErrorIs(t, rt.NotifyAttention(ctx, item, original), errRecoveryPending)
	first := attentionReceipt(t, st)
	retireSupervisor(t, st, item.OrchestratorID)
	begun, err := st.BeginCoordinationDispatch(ctx, first.ID, domain.SessionModeChat, "", time.Now())
	require.NoError(t, err)
	require.False(t, begun, "the retired orchestrator must not accept a saved notice")
	require.NoError(t, coordinator.Process(ctx, first.ID))
	gap, err := rt.Progress(ctx, item)
	require.NoError(t, err)
	require.Equal(t, "unknown", gap.State)

	next := startReplacementChat(t, delivery, item.ProjectID)
	for range 2 {
		p, err := rt.Progress(ctx, item)
		require.NoError(t, err)
		require.Equal(t, "needs_attention", p.State)
		require.NotEqual(t, original.Boundary, p.Boundary)
		require.ErrorIs(t, rt.NotifyAttention(ctx, item, p), errRecoveryPending)
	}
	w := attentionReceipt(t, st)
	require.Equal(t, next, w.TargetSessionID)
	require.Equal(t, next, w.CallerSessionID)
	require.NotEqual(t, first.ID, w.ID)
	require.NoError(t, coordinator.Process(ctx, w.ID))
	require.Equal(t, 1, delivery.calls)
	inspection, err := s.Inspect(ctx, item.ID, next)
	require.NoError(t, err)
	require.Equal(t, item.OrchestratorID, inspection.Item.OrchestratorID, "preserve the launch owner")
	_, err = s.Message(ctx, item.ID, item.OrchestratorID, "old", "resolve conflicts", "queue")
	require.Error(t, err)

	sink := &queueMessageSink{}
	rt.Coordination = coordination.New(coordination.Deps{Store: st, Messenger: sink})
	work, err := s.Message(ctx, item.ID, next, "fix", "resolve conflicts", "queue")
	require.NoError(t, err)
	require.Equal(t, next, work.CallerSessionID)
	require.Equal(t, item.LeadSessionID, work.TargetSessionID)
	require.Equal(t, 1, sink.calls)
}

func TestReplacementAttentionRespectsOwnerAndStop(t *testing.T) {
	s, st, rt, _, _, item := attentionDeliveryFixture(t)
	ctx := t.Context()
	next := createSupervisor(t, st, item.ProjectID)
	_, err := s.Inspect(ctx, item.ID, next)
	require.Error(t, err, "a live launcher still owns supervision")
	retireSupervisor(t, st, item.OrchestratorID)
	p, err := rt.Progress(ctx, item)
	require.NoError(t, err)
	require.Equal(t, next, p.Supervisor)
	require.ErrorIs(t, rt.NotifyAttention(ctx, item, p), errRecoveryPending)
	w := attentionReceipt(t, st)
	owner, found, err := st.WorkQueueItemForRequest(ctx, w.ID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, item.ID, owner.ID)
	_, err = s.SetRunning(ctx, item.ProjectID, view(t, s).Queue.Revision, false)
	require.NoError(t, err)
	held, err := s.HoldWork(ctx, w)
	require.NoError(t, err)
	require.True(t, held)
	begun, err := st.BeginCoordinationDispatch(ctx, w.ID, domain.SessionModeChat, "", time.Now())
	require.NoError(t, err)
	require.False(t, begun)
	_, err = s.Message(ctx, item.ID, next, "stop", "resolve conflicts", "queue")
	require.Error(t, err)

	retireSupervisor(t, st, next)
	createSupervisor(t, st, item.ProjectID)
	held, err = s.HoldWork(ctx, w)
	require.NoError(t, err)
	require.True(t, held, "the old receipt must remain subject to Stop")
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
				if _, err := s.Reconcile(t.Context(), "p"); err != nil {
					t.Fatal("reservation wait escaped the item", err)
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
			if _, err := s.Reconcile(t.Context(), "p"); err != nil || read(t, s, i.ID).RuntimeFailures != 1 {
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
				if _, err := s.Reconcile(t.Context(), "p"); err != nil {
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
				if rows, err := st.ListFailedWorkQueueInputs(t.Context(), short.ID); err != nil || len(rows) != 0 {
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

package workqueue

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func reserveAttention(t *testing.T, rt *SessionRuntime, i domain.WorkQueueItem, n int) string {
	t.Helper()
	boundary := fmt.Sprintf("%024x", n)
	require.ErrorIs(t, rt.NotifyAttention(t.Context(), i, Progress{Boundary: boundary, Reason: missingPRAttention}), errRecoveryPending)
	return "queue-attention-" + i.ID + "-" + boundary
}

func attentionWork(t *testing.T, st *sqlite.Store, id string) domain.CoordinationWork {
	t.Helper()
	w, found, err := st.GetCoordinationWork(t.Context(), id)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "unavailable", w.WakeState)
	require.Nil(t, w.WakeAcceptedAt)
	return w
}

func cancelAttentionItem(t *testing.T, s *Service, st *sqlite.Store, rt *SessionRuntime, i domain.WorkQueueItem) {
	t.Helper()
	sessions := &followupSessions{store: st, caller: i.OrchestratorID, lead: i.LeadSessionID}
	rt.Sessions = sessions
	require.NoError(t, s.Cancel(t.Context(), i.ProjectID, i.ID, i.Revision))
	sweep(t, s, 1)
	require.Equal(t, "cancelled", read(t, s, i.ID).Outcome)
	require.Equal(t, 1, sessions.stops)
	require.Empty(t, sessions.resumed)
}

func TestAttentionCancellationKeepsHandledResultAndExactOwnership(t *testing.T) {
	ctx := t.Context()
	s, st, rt, c, delivery, i := attentionDeliveryFixture(t)
	handled := reserveAttention(t, rt, i, 1)
	require.NoError(t, c.Process(ctx, handled))
	require.NoError(t, st.AppendAssistantDelta(ctx, delivery.conversation, "reply", "attention-provider-turn", "Handled", "answer", time.Now()))
	require.NoError(t, st.SettleTurn(ctx, delivery.conversation, "attention-provider-turn", domain.TurnStateCompleted, "", time.Now()))
	pending := reserveAttention(t, rt, i, 2)
	repaired := reserveAttention(t, rt, i, 3)
	require.NoError(t, st.FinishCoordinationWork(ctx, repaired, "completed", "earlier repair", "", time.Now()))
	prior := attentionWork(t, st, repaired)

	// The shorter ID must not own a longer item's notice even if the longer
	// item has not been loaded into a scheduler pass.
	short := add(t, s, "attention", i.LaneID)
	long := add(t, s, "attention-delivery-other", i.LaneID)
	for _, other := range []*domain.WorkQueueItem{&short, &long} {
		other.OrchestratorID = i.OrchestratorID
		require.NoError(t, st.UpdateWorkQueueItem(ctx, *other))
	}
	shortID, longID := reserveAttention(t, rt, short, 4), reserveAttention(t, rt, long, 5)
	require.NoError(t, st.CancelWorkQueueRequests(ctx, short.ID, time.Now()))
	require.Equal(t, "cancelled", attentionWork(t, st, shortID).Outcome)
	require.Equal(t, "pending", attentionWork(t, st, pending).Phase)
	require.Equal(t, "running", attentionWork(t, st, handled).Phase)

	unrelated := []string{"ordinary-self", "queue-attention-" + i.ID + "-" + strings.Repeat("z", 24), "queue-attention-" + i.ID + "-absent-" + strings.Repeat("a", 24)}
	for _, id := range unrelated {
		_, err := c.TrackQueueInput(ctx, id, i.OrchestratorID, "unrelated")
		require.NoError(t, err)
		_, found, err := st.WorkQueueItemForRequest(ctx, id)
		require.NoError(t, err)
		require.False(t, found)
	}
	// Even a well-formed ID is insufficient with conflicting provenance.
	for n, target := range []domain.SessionID{coordinationActor(t, st), i.OrchestratorID, createSupervisor(t, st, i.ProjectID)} {
		id := fmt.Sprintf("queue-attention-%s-%024x", i.ID, 10+n)
		m := queueFollowupMetadata(i, id, "unrelated")
		if target == i.OrchestratorID {
			m.SourceKind = domain.MessageSourceAgent
		}
		_, err := c.TrackQueueInput(ctx, id, target, "unrelated", m)
		require.NoError(t, err)
		_, found, err := st.WorkQueueItemForRequest(ctx, id)
		require.NoError(t, err)
		require.False(t, found)
		unrelated = append(unrelated, id)
	}
	owned, err := st.ListWorkQueueOwnedRequests(ctx, i.ID)
	require.NoError(t, err)
	require.Len(t, owned, 1)
	require.Equal(t, domain.WorkQueueLeadRequestID(i.ID), owned[0].ID)
	cancelAttentionItem(t, s, st, rt, i)
	require.Equal(t, "cancelled", attentionWork(t, st, pending).Outcome)
	require.Equal(t, "completed", attentionWork(t, st, handled).Outcome)
	require.Equal(t, "Handled", attentionWork(t, st, handled).ResultExcerpt)
	require.Equal(t, prior, attentionWork(t, st, repaired))
	for _, id := range append(unrelated, longID) {
		require.Equal(t, "pending", attentionWork(t, st, id).Phase)
	}
	// A reservation finishing after cancellation cleanup must still be retired.
	late := reserveAttention(t, rt, i, 6)
	require.NoError(t, c.Process(ctx, late))
	require.Equal(t, "cancelled", attentionWork(t, st, late).Outcome)
	require.Equal(t, 1, delivery.calls)
}

func TestAttentionCancellationPreservesUnknownDelivery(t *testing.T) {
	ctx := t.Context()
	s, st, rt, c, delivery, i := attentionDeliveryFixture(t)
	dispatching, missing := reserveAttention(t, rt, i, 1), reserveAttention(t, rt, i, 2)
	for _, id := range []string{dispatching, missing} {
		begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", time.Now())
		require.NoError(t, err)
		require.True(t, begun)
	}
	require.NoError(t, st.AcceptCoordinationChatTurn(ctx, missing, "missing", time.Now()))
	cancelAttentionItem(t, s, st, rt, i)
	orch, _, err := st.GetSession(ctx, i.OrchestratorID)
	require.NoError(t, err)
	orch.Activity.State, orch.IsTerminated = domain.ActivityExited, true
	require.NoError(t, st.UpdateSession(ctx, orch))
	require.NoError(t, c.RunOnce(ctx))
	require.Equal(t, "dispatching", attentionWork(t, st, dispatching).Phase)
	require.Equal(t, "running", attentionWork(t, st, missing).Phase)
	reason, err := st.DaemonUpdateBlocker(ctx)
	require.NoError(t, err)
	require.Equal(t, "Job in progress", reason)
	require.Zero(t, delivery.calls)
}

func TestAttentionCancellationDuringDelivery(t *testing.T) {
	ctx := t.Context()
	s, st, rt, c, delivery, i := attentionDeliveryFixture(t)
	id := reserveAttention(t, rt, i, 1)
	// Provider acceptance is durable, but the dispatch call hasn't returned.
	begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", time.Now())
	require.NoError(t, err)
	require.True(t, begun)
	require.NoError(t, delivery.Submit(ctx, i.OrchestratorID, "attention", domain.CoordinationWorkDeliveryID(id), i.OrchestratorID, nil))
	// The batched source will already say completed while the absorbing
	// provider turn is active. Keep both receipts outstanding.
	batched := reserveAttention(t, rt, i, 2)
	begun, err = st.BeginCoordinationDispatch(ctx, batched, domain.SessionModeChat, "", time.Now())
	require.NoError(t, err)
	require.True(t, begun)
	_, err = st.AppendUserMessage(ctx, delivery.conversation, i.OrchestratorID, "attention-generation", domain.ConversationMessage{
		ID: "queued", Text: "attention", ClientMessageID: domain.CoordinationWorkDeliveryID(batched), Origin: domain.MessageOriginAutomation,
	}, "source", time.Now())
	require.NoError(t, err)
	require.NoError(t, st.AcceptCoordinationChatTurn(ctx, batched, "source", time.Now()))
	_, err = st.ClaimQueuedBatch(ctx, delivery.conversation, false, 1, time.Now())
	require.NoError(t, err)
	require.NoError(t, st.CompleteQueuedBatch(ctx, delivery.conversation, []string{"source"}, "attention-provider-turn", "", time.Now()))
	cancelAttentionItem(t, s, st, rt, i)
	w := attentionWork(t, st, id)
	require.Equal(t, "running", w.Phase)
	require.Equal(t, "attention-turn", w.TargetTurnID)
	require.NoError(t, c.RunOnce(ctx))
	require.Nil(t, attentionWork(t, st, id).CompletedAt)
	require.Equal(t, "running", attentionWork(t, st, batched).Phase)
	reason, err := st.DaemonUpdateBlocker(ctx)
	require.NoError(t, err)
	require.Equal(t, "Agent turn active or pending", reason)
	require.NoError(t, st.SettleTurn(ctx, delivery.conversation, "attention-provider-turn", domain.TurnStateCompleted, "", time.Now()))
	require.NoError(t, c.RunOnce(ctx))
	require.Equal(t, "completed", attentionWork(t, st, id).Outcome)
	require.Equal(t, "completed", attentionWork(t, st, batched).Outcome)
	require.Equal(t, 1, delivery.calls)
}

func TestAttentionCancellationWinsBeforeDispatchIntent(t *testing.T) {
	for _, phase := range []string{"pending", "dispatching"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			s, st, rt, _, delivery, i := attentionDeliveryFixture(t)
			id := reserveAttention(t, rt, i, 1)
			if phase == "dispatching" {
				begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", time.Now())
				require.NoError(t, err)
				require.True(t, begun)
			}
			prior := attentionWork(t, st, id)
			// Save cancellation after the final service check, before writer admission.
			var c *coordination.Service
			c = coordination.New(coordination.Deps{Store: st, Messenger: delivery, HoldWork: func(ctx context.Context, w domain.CoordinationWork) (bool, error) {
				held, err := s.HoldWork(ctx, w)
				if !held && c.QueueRequestInFlight(w.ID, i.ProjectID) {
					require.NoError(t, s.Cancel(ctx, i.ProjectID, i.ID, i.Revision))
				}
				return held, err
			}})
			require.NoError(t, c.Process(ctx, id))
			require.True(t, read(t, s, i.ID).CancelRequested)
			require.NoError(t, c.RunOnce(ctx))
			require.Zero(t, delivery.calls)
			w := attentionWork(t, st, id)
			if phase == "dispatching" {
				require.Equal(t, prior.DispatchStartedAt, w.DispatchStartedAt)
				require.Equal(t, "dispatching", w.Phase)
				require.Nil(t, w.AcceptedAt)
				require.Nil(t, w.CompletedAt)
			} else {
				require.Equal(t, "cancelled", w.Outcome)
			}
		})
	}
}

func TestStoppedQueueObservesAttentionAfterSuccessfulCompletion(t *testing.T) {
	for _, state := range []domain.TurnState{domain.TurnStateInterrupted, domain.TurnStateCancelled} {
		t.Run(string(state), func(t *testing.T) {
			ctx := t.Context()
			s, st, rt, c, delivery, i := attentionDeliveryFixture(t)
			require.False(t, i.Settings.AutoMerge)
			id := reserveAttention(t, rt, i, 1)
			require.NoError(t, c.Process(ctx, id))
			require.Equal(t, "running", attentionWork(t, st, id).Phase)
			now := time.Now().UTC()
			i.State, i.Phase, i.Outcome, i.CompletedAt = "completed", "completed", "completed", &now
			i.Error = ""
			require.NoError(t, st.UpdateWorkQueueItem(ctx, i))
			lead, _, err := st.GetSession(ctx, i.LeadSessionID)
			require.NoError(t, err)
			lead.Activity.State = domain.ActivityExited
			require.NoError(t, st.UpdateSession(ctx, lead))
			stopQueue(t, s)
			require.NoError(t, st.SettleTurn(ctx, delivery.conversation, "attention-provider-turn", state, "", now))
			reason, err := st.DaemonUpdateBlocker(ctx)
			require.NoError(t, err)
			require.Equal(t, "Job in progress", reason)
			for range 2 {
				require.NoError(t, c.RunOnce(ctx))
				w := attentionWork(t, st, id)
				require.Equal(t, string(state), w.Outcome)
				require.NotNil(t, w.CompletedAt)
			}
			reason, err = st.DaemonUpdateBlocker(ctx)
			require.NoError(t, err)
			require.Empty(t, reason)
			require.Equal(t, 1, delivery.calls)
			require.Equal(t, "completed", read(t, s, i.ID).Outcome)
			require.False(t, view(t, s).Queue.Running)
		})
	}
}

func TestManualHoldObservesAttentionWithoutReplaying(t *testing.T) {
	for _, state := range []domain.TurnState{domain.TurnStateFailed, domain.TurnStateRecovered, domain.TurnStateInterrupted, domain.TurnStateCancelled, domain.TurnStateCompleted} {
		t.Run(string(state), func(t *testing.T) {
			ctx := t.Context()
			s, st, rt, c, delivery, i := attentionDeliveryFixture(t)
			id := reserveAttention(t, rt, i, 1)
			require.NoError(t, c.Process(ctx, id))
			pending := reserveAttention(t, rt, i, 2)
			i.Error = manualInterventionPrefix + "another request failed"
			require.NoError(t, st.UpdateWorkQueueItem(ctx, i))
			require.NoError(t, st.SettleTurn(ctx, delivery.conversation, "attention-provider-turn", state, "provider detail", time.Now()))
			require.NoError(t, c.RunOnce(ctx))
			w := attentionWork(t, st, id)
			if state == domain.TurnStateRecovered {
				require.Equal(t, "delivery_unknown", w.Outcome)
			} else {
				require.Equal(t, string(state), w.Outcome)
			}
			require.Equal(t, "pending", attentionWork(t, st, pending).Phase)
			require.Equal(t, i.Error, read(t, s, i.ID).Error)
			require.Equal(t, 1, delivery.calls)
		})
	}
}

func TestCancelledNativeAttentionRequiresMatchingEnd(t *testing.T) {
	ctx := t.Context()
	s, st, rt, c, delivery, i := attentionDeliveryFixture(t)
	orch, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: i.ProjectID, Kind: domain.KindOrchestrator, Mode: domain.SessionModeTUI,
		Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch"}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	require.NoError(t, err)
	i.OrchestratorID = orch.ID
	require.NoError(t, st.UpdateWorkQueueItem(ctx, i))
	i = read(t, s, i.ID)
	id := reserveAttention(t, rt, i, 1)
	begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeTUI, "launch", time.Now())
	require.NoError(t, err)
	require.True(t, begun)
	signal := func(event, turn string) {
		t.Helper()
		rec, _, err := st.GetSession(ctx, orch.ID)
		require.NoError(t, err)
		rec.UpdatedAt = time.Now().UTC()
		applied, err := st.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, "", ports.ActivitySignal{
			Event: event, CoordinationID: domain.CoordinationWorkDeliveryID(id), ProviderTurnID: turn, Timestamp: rec.UpdatedAt, CoordinationProtocol: 1})
		require.NoError(t, err)
		require.True(t, applied)
	}
	signal("user-prompt-submit", "turn")
	cancelAttentionItem(t, s, st, rt, i)
	signal("interrupt", "other")
	require.NoError(t, c.RunOnce(ctx))
	require.Equal(t, "running", attentionWork(t, st, id).Phase)
	signal("interrupt", "turn")
	require.Equal(t, "interrupted", attentionWork(t, st, id).Outcome)
	require.Zero(t, delivery.calls)
}

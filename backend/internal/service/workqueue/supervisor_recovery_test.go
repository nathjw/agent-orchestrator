package workqueue

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestSupervisorReplacedDuringQueueFollowup(t *testing.T) {
	ctx := t.Context()
	s, st, rt, coordinator, delivery, item := attentionDeliveryFixtureWithMode(t, domain.SessionModeChat)
	setConflict(rt)
	sink := &queueMessageSink{}
	rt.Coordination = coordination.New(coordination.Deps{Store: st, Messenger: sink, HoldWork: s.HoldWork})
	work, err := s.Message(ctx, item.ID, item.OrchestratorID, "fix", "resolve conflicts", "queue")
	require.NoError(t, err)
	_, err = st.AppendUserMessage(ctx, "lead", item.LeadSessionID, "generation", domain.ConversationMessage{
		ID: "followup", Text: "resolve conflicts", ClientMessageID: domain.CoordinationWorkDeliveryID(work.ID), Origin: domain.MessageOriginAutomation,
	}, "followup-turn", time.Now())
	require.NoError(t, err)
	require.NoError(t, st.BindTurnToProvider(ctx, "followup-turn", "followup-provider", time.Now()))
	require.NoError(t, rt.Coordination.Process(ctx, work.ID))
	running, err := rt.Coordination.Get(ctx, work.ID)
	require.NoError(t, err)
	require.Equal(t, "running", running.Phase)

	retireSupervisor(t, st, item.OrchestratorID)
	next := startReplacementChat(t, delivery, item.ProjectID)
	require.NoError(t, st.SettleTurn(ctx, "lead", "followup-provider", domain.TurnStateCompleted, "", time.Now()))
	require.NoError(t, rt.Coordination.Process(ctx, work.ID))
	require.NoError(t, rt.Coordination.Process(ctx, work.ID))
	receipt, err := rt.Coordination.Get(ctx, work.ID)
	require.NoError(t, err)
	require.Equal(t, "completed", receipt.Outcome)
	require.Equal(t, "pending", receipt.WakeState)
	require.Equal(t, item.OrchestratorID, receipt.CallerSessionID)
	require.Equal(t, 1, sink.calls)

	rt.Coordination = coordinator
	for attempt := range 2 {
		p, err := rt.Progress(ctx, item)
		require.NoError(t, err)
		require.Equal(t, "needs_attention", p.State)
		require.Equal(t, next, p.Supervisor)
		err = rt.NotifyAttention(ctx, item, p)
		if attempt == 0 {
			require.ErrorIs(t, err, errRecoveryPending)
		} else {
			require.NoError(t, err)
		}
		w := attentionWork(t, st, attentionID(item.ID, p.Boundary))
		require.Equal(t, next, w.TargetSessionID)
		require.NoError(t, coordinator.Process(ctx, w.ID))
	}
	require.Equal(t, 1, delivery.calls)
	settled, err := rt.settledOwnedWork(ctx, item)
	require.NoError(t, err)
	require.True(t, settled)
	saved, err := coordinator.Get(ctx, work.ID)
	require.NoError(t, err)
	require.Equal(t, receipt, saved)
}

func setSupervisorActivity(t *testing.T, st *sqlite.Store, id domain.SessionID, state domain.ActivityState) {
	t.Helper()
	rec, found, err := st.GetSession(t.Context(), id)
	require.NoError(t, err)
	require.True(t, found)
	require.False(t, rec.IsTerminated)
	rec.Activity.State = state
	require.NoError(t, st.UpdateSession(t.Context(), rec))
}

func TestStoppedQueueSupervisorResumesSameConflict(t *testing.T) {
	for _, phase := range []string{"before reservation", "pending", "dispatching"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			_, st, rt, coordinator, delivery, item := attentionDeliveryFixtureWithMode(t, domain.SessionModeChat)
			setConflict(rt)
			p, err := rt.Progress(ctx, item)
			require.NoError(t, err)
			require.Equal(t, "needs_attention", p.State)
			id := attentionID(item.ID, p.Boundary)
			if phase != "before reservation" {
				require.ErrorIs(t, rt.NotifyAttention(ctx, item, p), errRecoveryPending)
				if phase == "dispatching" {
					begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", time.Now())
					require.NoError(t, err)
					require.True(t, begun)
				}
			}
			setSupervisorActivity(t, st, item.OrchestratorID, domain.ActivityExited)
			switch phase {
			case "before reservation":
				createSupervisor(t, st, item.ProjectID) // A stop must not transfer ownership.
			case "pending":
				begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", time.Now())
				require.NoError(t, err)
				require.False(t, begun)
			case "dispatching":
				admitted, err := st.AdmitQueueAttentionRecovery(ctx, id, item.OrchestratorID)
				require.NoError(t, err)
				require.False(t, admitted)
			}
			if phase != "before reservation" {
				require.NoError(t, coordinator.Process(ctx, id))
				require.Equal(t, phase, attentionWork(t, st, id).Phase)
			}
			stopped, err := rt.Progress(ctx, item)
			require.NoError(t, err)
			require.Equal(t, "unknown", stopped.State)
			require.Zero(t, delivery.calls)
			setSupervisorActivity(t, st, item.OrchestratorID, domain.ActivityIdle)
			resumed, err := rt.Progress(ctx, item)
			require.NoError(t, err)
			require.Equal(t, p, resumed)
			require.ErrorIs(t, rt.NotifyAttention(ctx, item, resumed), errRecoveryPending)
			require.Equal(t, id, attentionReceipt(t, st).ID)
			require.NoError(t, coordinator.Process(ctx, id))
			require.NoError(t, coordinator.Process(ctx, id))
			require.Equal(t, 1, delivery.calls)
			require.Equal(t, "running", attentionWork(t, st, id).Phase)
		})
	}
}

func TestHibernatedQueueSupervisorRemainsEligible(t *testing.T) {
	ctx := t.Context()
	_, st, rt, coordinator, delivery, item := attentionDeliveryFixtureWithMode(t, domain.SessionModeChat)
	setConflict(rt)
	setSupervisorActivity(t, st, item.OrchestratorID, domain.ActivityExited)
	rec, found, err := st.GetSession(ctx, item.OrchestratorID)
	require.NoError(t, err)
	require.True(t, found)
	now := time.Now()
	ok, err := st.SetSessionHibernated(ctx, rec.ID, rec.Revision, &now)
	require.NoError(t, err)
	require.True(t, ok)
	p, err := rt.Progress(ctx, item)
	require.NoError(t, err)
	require.Equal(t, "needs_attention", p.State)
	require.ErrorIs(t, rt.NotifyAttention(ctx, item, p), errRecoveryPending)
	require.NoError(t, coordinator.Process(ctx, attentionReceipt(t, st).ID))
	require.Equal(t, 1, delivery.calls)
}

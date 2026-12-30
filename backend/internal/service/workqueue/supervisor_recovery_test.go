package workqueue

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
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

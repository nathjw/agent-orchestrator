package workqueue

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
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
	require.Equal(t, "unavailable", receipt.WakeState)
	require.Nil(t, receipt.WakeAcceptedAt)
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

func TestTerminalSupervisorResumeProtocolGrace(t *testing.T) {
	for _, scenario := range []string{"acknowledged", "timeout", "later idle", "uncertain write"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			s, st, rt, _, _, item := attentionDeliveryFixture(t)
			now := time.Now().UTC().Add(-time.Minute)
			orch, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: item.ProjectID, Kind: domain.KindOrchestrator,
				Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{RuntimeLaunchID: "original"},
				Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
			require.NoError(t, err)
			item.OrchestratorID = orch.ID
			require.NoError(t, st.UpdateWorkQueueItem(ctx, item))
			item = read(t, s, item.ID)
			sink := &queueMessageSink{}
			c := coordination.New(coordination.Deps{Store: st, Messenger: sink, HoldWork: s.HoldWork,
				NativeSupported: func(domain.AgentHarness) bool { return true }, Now: func() time.Time { return now }})
			rt.Coordination = c
			signal := func(event, key string) {
				t.Helper()
				rec, found, err := st.GetSession(ctx, orch.ID)
				require.NoError(t, err)
				require.True(t, found)
				rec.UpdatedAt = now
				applied, err := st.UpdateSessionFromActivitySignalAndRecordCoordination(ctx, rec, rec.Revision, "", ports.ActivitySignal{
					Event: event, LaunchID: rec.Metadata.RuntimeLaunchID, CoordinationID: key, ProviderTurnID: "turn", Timestamp: now, CoordinationProtocol: 1})
				require.NoError(t, err)
				require.True(t, applied)
			}
			signal("session-start", "")
			id := reserveAttention(t, rt, item, 1)
			if scenario == "uncertain write" {
				begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeTUI, "original", now)
				require.NoError(t, err)
				require.True(t, begun)
			}
			setSupervisorActivity(t, st, orch.ID, domain.ActivityExited)
			now = now.Add(45 * time.Second)
			require.NoError(t, c.Process(ctx, id))
			require.Zero(t, sink.calls)
			require.NoError(t, lifecycle.New(st, nil).MarkSpawned(ctx, orch.ID, domain.SessionMetadata{RuntimeLaunchID: "resumed"}))
			resumed, found, err := st.GetSession(ctx, orch.ID)
			require.NoError(t, err)
			require.True(t, found)
			launch := resumed.Activity.LastActivityAt
			require.Greater(t, launch.Sub(attentionWork(t, st, id).CreatedAt), 30*time.Second)
			now = launch.Add(time.Second)
			require.NoError(t, c.Process(ctx, id))
			require.Zero(t, sink.calls)
			if scenario == "uncertain write" {
				require.Equal(t, "delivery_unknown", attentionWork(t, st, id).Outcome)
				signal("session-start", "")
				require.NoError(t, c.Process(ctx, id))
				require.Zero(t, sink.calls)
				return
			}
			require.Equal(t, "pending", attentionWork(t, st, id).Phase)
			now = launch.Add(29 * time.Second)
			require.NoError(t, c.Process(ctx, id))
			require.Equal(t, "pending", attentionWork(t, st, id).Phase)
			require.Zero(t, sink.calls)
			if scenario == "timeout" || scenario == "later idle" {
				require.NoError(t, st.TouchCoordinationWork(ctx, id, now))
				resumed.UpdatedAt = now
				if scenario == "later idle" {
					resumed.FirstSignalAt = launch.Add(5 * time.Second)
					resumed.Activity.LastActivityAt = now
				}
				require.NoError(t, st.UpdateSession(ctx, resumed))
				now = launch.Add(30 * time.Second)
				require.NoError(t, c.Process(ctx, id))
				require.Equal(t, "failed", attentionWork(t, st, id).Outcome)
				require.Zero(t, sink.calls)
				return
			}
			signal("session-start", "")
			require.NoError(t, c.Process(ctx, id))
			require.Equal(t, "resumed", attentionWork(t, st, id).TargetLaunchID)
			signal("user-prompt-submit", domain.CoordinationWorkDeliveryID(id))
			require.NoError(t, c.Process(ctx, id))
			require.Equal(t, "running", attentionWork(t, st, id).Phase)
			require.Equal(t, 1, sink.calls)
		})
	}
}

func TestSettlementChecksAllPendingSupervisors(t *testing.T) {
	_, st, rt, _, _, item := attentionDeliveryFixture(t)
	retireSupervisor(t, st, item.OrchestratorID)
	next := createSupervisor(t, st, item.ProjectID)
	followup := func(caller domain.SessionID, suffix string) domain.CoordinationWork {
		id := "queue-followup-" + item.ID + "-" + suffix
		return domain.CoordinationWork{
			ID: id, CallerSessionID: caller, TargetSessionID: item.LeadSessionID, Operation: "send",
			Phase: "finished", Outcome: "completed", WakeState: "pending",
			MessageMetadata: queueMessageMetadata(item, domain.MessageIntentWorkflowFollowup, id),
		}
	}
	requests := []domain.CoordinationWork{followup(item.OrchestratorID, "first"), followup(next, "second")}
	work, err := rt.checkOwnedWork(t.Context(), item, requests)
	require.NoError(t, err)
	require.Equal(t, "wake_pending", work.Requests.Reason)
	require.Equal(t, requests[1].ID, work.Requests.Evidence)

	retireSupervisor(t, st, next)
	work, err = rt.checkOwnedWork(t.Context(), item, requests)
	require.NoError(t, err)
	require.True(t, work.Settlement().OK())
	require.Len(t, work.Members, 1)
	require.Equal(t, item.LeadSessionID, work.Members[0].ID)

	requests[1].Outcome = "delivery_unknown"
	_, err = rt.checkOwnedWork(t.Context(), item, requests)
	require.ErrorContains(t, err, requests[1].ID)
}

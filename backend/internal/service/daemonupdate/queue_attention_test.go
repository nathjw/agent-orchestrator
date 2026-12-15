package daemonupdate

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestCancelledAttentionUnblocksUpdateAfterRestart(t *testing.T) {
	ctx, dir, now := t.Context(), t.TempDir(), time.Now().UTC()
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, st.Close()) })
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	require.NoError(t, st.EnsureWorkQueue(ctx, "p", "lane", now))
	queue, _, err := st.GetWorkQueue(ctx, "p")
	require.NoError(t, err)
	queue, err = st.SetWorkQueueRunning(ctx, "p", queue.Revision, true, "ready", now)
	require.NoError(t, err)
	orch, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat,
		Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	item, err := st.CreateWorkQueueItem(ctx, domain.WorkQueueItem{ID: "wq-test-1", ProjectID: "p", LaneID: "lane", Title: "Task",
		Prompt: "Task", CreationHash: "hash", CreatedAt: now, Settings: domain.WorkQueueSettings{Mode: domain.SessionModeChat,
			Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto}}}})
	require.NoError(t, err)
	item.OrchestratorID, item.LeadSessionID = orch.ID, "lead"
	require.NoError(t, st.UpdateWorkQueueItem(ctx, item))
	item, _, err = st.GetWorkQueueItem(ctx, item.ID)
	require.NoError(t, err)
	_, err = st.CreateConversation(ctx, "chat", domain.ConversationScopeSession, "p", orch.ID, now)
	require.NoError(t, err)
	require.NoError(t, st.ClaimChatControllerGeneration(ctx, orch.ID, "gen"))
	c := coordination.New(coordination.Deps{Store: st})
	var ids, turns []string
	for n := range 7 {
		id, turn := fmt.Sprintf("queue-attention-%s-%024x", item.ID, n), fmt.Sprintf("turn-%d", n)
		ids, turns = append(ids, id), append(turns, turn)
		if n == 0 {
			// Older rows may have no producer metadata.
			_, _, err = st.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: id, Operation: "send",
				CallerSessionID: orch.ID, TargetSessionID: orch.ID, RequestHash: "legacy", PayloadJSON: "{}", WakeState: "unavailable", CreatedAt: now})
		} else {
			_, err = c.TrackQueueInput(ctx, id, orch.ID, "Attention")
		}
		require.NoError(t, err)
		begun, err := st.BeginCoordinationDispatch(ctx, id, domain.SessionModeChat, "", now)
		require.NoError(t, err)
		require.True(t, begun)
		_, err = st.AppendUserMessage(ctx, "chat", orch.ID, "gen", domain.ConversationMessage{ID: "msg-" + turn,
			Text: "Attention", ClientMessageID: domain.CoordinationWorkDeliveryID(id), Origin: domain.MessageOriginAutomation}, turn, now)
		require.NoError(t, err)
		if n == 0 {
			require.NoError(t, st.BindTurnToProvider(ctx, turn, "provider", now))
		}
		require.NoError(t, st.AcceptCoordinationChatTurn(ctx, id, turn, now))
	}
	batch, err := st.ClaimQueuedBatch(ctx, "chat", false, 6, now)
	require.NoError(t, err)
	require.Len(t, batch, 6)
	require.NoError(t, st.CompleteQueuedBatch(ctx, "chat", turns[1:], "provider", "", now))
	require.NoError(t, st.AppendAssistantDelta(ctx, "chat", "answer", "provider", "Handled", "response", now))
	require.NoError(t, st.SettleTurn(ctx, "chat", "provider", domain.TurnStateCompleted, "", now))

	// Reproduce the persisted state of an older daemon, bypassing new cancellation cleanup.
	item.State, item.Phase, item.Outcome, item.CancelRequested = "completed", "completed", "cancelled", true
	item.CompletedAt, item.UpdatedAt = &now, now
	item.Error = "Manual intervention required: separate input failed"
	require.NoError(t, st.UpdateWorkQueueItem(ctx, item))
	_, err = st.SetWorkQueueRunning(ctx, "p", queue.Revision, false, "ready", now)
	require.NoError(t, err)
	orch, _, err = st.GetSession(ctx, orch.ID)
	require.NoError(t, err)
	orch.Activity.State, orch.IsTerminated = domain.ActivityExited, true
	require.NoError(t, st.UpdateSession(ctx, orch))
	require.NoError(t, st.Close())
	reopened, err := sqlite.Open(dir)
	require.NoError(t, err)
	st = reopened

	gate := new(dispatch.Gate)
	u, err := New(ctx, Config{HostID: "host", Mode: ASB, Installed: Offer{Tag: "v0.1.1"}, Store: st, Gate: gate,
		Blocker: func(ctx context.Context) string {
			reason, err := st.DaemonUpdateBlocker(ctx)
			require.NoError(t, err)
			return reason
		}})
	require.NoError(t, err)
	feed := testFeed("v0.1.2")
	require.NoError(t, u.Host(ctx, HostMessage{HostID: "host", Action: "apply", Feed: &feed}))
	claim := HostMessage{HostID: "host", Action: "claim", Transaction: u.Status().Transaction, Tag: feed.Tag}
	require.ErrorIs(t, u.Host(ctx, claim), ErrConflict)
	require.Equal(t, "Job in progress", u.Status().Reason)

	q := workqueue.New(workqueue.Deps{Store: st})
	c = coordination.New(coordination.Deps{Store: st, HoldWork: q.HoldWork, QueueNoticeGate: q.QueueNoticeGate})
	c.DispatchGate = gate
	before, err := st.LatestSeq(ctx)
	require.NoError(t, err)
	require.NoError(t, c.RunOnce(ctx))
	after, err := st.LatestSeq(ctx)
	require.NoError(t, err)
	require.Equal(t, before+7, after)
	require.NoError(t, c.RunOnce(ctx))
	again, err := st.LatestSeq(ctx)
	require.NoError(t, err)
	require.Equal(t, after, again)
	for n, id := range ids {
		w, found, err := st.GetCoordinationWork(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, "finished", w.Phase)
		require.Equal(t, "completed", w.Outcome)
		require.Equal(t, "Handled", w.ResultExcerpt)
		require.Equal(t, turns[n], w.TargetTurnID)
		require.NotNil(t, w.CompletedAt)
		require.Equal(t, "unavailable", w.WakeState)
		require.Nil(t, w.WakeAcceptedAt)
	}
	saved, _, err := st.GetWorkQueueItem(ctx, item.ID)
	require.NoError(t, err)
	require.Equal(t, "cancelled", saved.Outcome)
	require.Equal(t, item.Error, saved.Error)
	queue, _, err = st.GetWorkQueue(ctx, "p")
	require.NoError(t, err)
	require.False(t, queue.Running)
	orch, _, err = st.GetSession(ctx, orch.ID)
	require.NoError(t, err)
	require.True(t, orch.IsTerminated)
	require.NoError(t, u.Host(ctx, claim))
	require.Equal(t, "switching", u.Status().Phase)
}

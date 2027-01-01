package workqueue

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestMissingPRRequiresNormalCompletion(t *testing.T) {
	item := domain.WorkQueueItem{
		ID: "item", State: "in_progress", Phase: "running", LeadSessionID: "lead", OrchestratorID: "original",
		Settings: domain.WorkQueueSettings{WorkflowRef: "ao.implementation@1", WorkflowSnapshot: "saved", AutoReview: true},
	}
	lead := domain.SessionRecord{ID: "lead", Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}}
	root := domain.CoordinationWork{ID: domain.WorkQueueLeadRequestID(item.ID), TargetSessionID: lead.ID, Operation: "spawn", Phase: "finished", Outcome: "completed"}
	st := progressStore{readyStore: readyStore{settled: true, requests: []domain.CoordinationWork{root}, agents: []domain.SessionRecord{lead}}, work: root,
		latest: domain.ConversationTurn{ID: "turn", State: domain.TurnStateCompleted, HandledBySessionID: lead.ID}}
	sessions := &readySessions{task: domain.Session{SessionRecord: lead, StatusReadiness: "ready"}}
	runtime := SessionRuntime{Sessions: sessions, Store: &st}
	progress := func() Progress {
		t.Helper()
		p, err := runtime.Progress(t.Context(), item)
		require.NoError(t, err)
		return p
	}
	p := progress()
	require.Equal(t, recoverMissingPR, p.State)
	require.Equal(t, lead.ID, p.recipient(item))
	for _, state := range []domain.TurnState{domain.TurnStateFailed, domain.TurnStateCancelled, domain.TurnStateInterrupted, domain.TurnStateRecovered, domain.TurnStateRunning, domain.TurnStateQueued} {
		st.latest.State = state
		require.False(t, AttentionEvidence(item, progress()).Check.OK(), state)
	}
	st.latest.State = domain.TurnStateCompleted
	for _, state := range []domain.ActivityState{domain.ActivityBlocked, domain.ActivityWaitingInput, domain.ActivityExited, domain.ActivityActive, ""} {
		sessions.task.Activity.State = state
		require.False(t, AttentionEvidence(item, progress()).Check.OK(), state)
	}
	sessions.task.Activity.State = domain.ActivityIdle
	sessions.task.TaskAgentStopPending = true
	require.Equal(t, "unknown", progress().State)
	sessions.task.TaskAgentStopPending = false
	item.CancelRequested = true
	require.Equal(t, "unknown", progress().State)
	item.CancelRequested = false
	st.work.Outcome = "failed"
	require.Equal(t, "unknown", progress().State)
	st.work.Outcome = "completed"
	st.requests = append(st.requests, domain.CoordinationWork{ID: "pending", Phase: "pending"})
	require.Equal(t, "active", progress().State)
	st.requests[1] = domain.CoordinationWork{ID: "failure", Phase: "finished", WakeState: "unavailable", Outcome: "failed"}
	require.Equal(t, "unknown", progress().State)
	st.requests = st.requests[:1]

	// Later turns and human retries cannot grant additional automated turns.
	item.Attempt, item.OrchestratorID, st.latest.ID = "retry", "replacement", "another"
	require.Equal(t, p.Boundary, progress().Boundary)
	st.requests = append(st.requests, domain.CoordinationWork{
		ID: p.Boundary, TargetSessionID: lead.ID, CallerSessionID: lead.ID, Operation: "send", WakeState: "unavailable",
		Phase: "finished", Outcome: "completed", MessageMetadata: queueFollowupMetadata(item, p.Boundary, p.Reason),
	})
	require.Equal(t, "manual_intervention", progress().State)
	item.PRCycle++
	require.Equal(t, recoverMissingPR, progress().State)
	require.NotEqual(t, p.Boundary, progress().Boundary)

	// Terminal idle alone cannot identify the completed assignment.
	now := time.Now()
	sessions.task.Mode = domain.SessionModeTUI
	sessions.task.Metadata.RuntimeLaunchID = "current"
	require.Equal(t, "unknown", progress().State)
	st.work.TargetLaunchID, st.work.TargetMode, st.work.CompletedAt = "current", domain.SessionModeTUI, &now
	require.Equal(t, recoverMissingPR, progress().State)
	sessions.task.Metadata.LatestUserPromptAt = now.Add(time.Second)
	require.Equal(t, "unknown", progress().State)
}

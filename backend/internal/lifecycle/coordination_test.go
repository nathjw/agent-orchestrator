package lifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestRecoveredCoordinationCompletionPreservesNewerHumanPrompt(t *testing.T) {
	st, err := sqlite.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx, now := context.Background(), time.Now().UTC()
	rec, err := st.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindWorker, Harness: domain.HarnessDeepSeek, Mode: domain.SessionModeTUI,
		Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch-one", AgentSessionID: "native-one", AgentSessionIDLaunchID: "launch-one"},
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	caller, err := st.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindOrchestrator, Harness: domain.HarnessDeepSeek, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	work := domain.CoordinationWork{ID: "review-one", CallerSessionID: caller.ID, TargetSessionID: rec.ID, Operation: "send", RequestHash: "fixture", PayloadJSON: `{}`, CreatedAt: now}
	if _, _, err := st.ReserveCoordinationWork(ctx, work); err != nil {
		t.Fatal(err)
	}
	if _, err := st.BeginCoordinationDispatch(ctx, work.ID, domain.SessionModeTUI, "launch-one", now); err != nil {
		t.Fatal(err)
	}
	m := New(st, nil)
	signal := ports.ActivitySignal{Valid: true, State: domain.ActivityActive, ExpectedHarness: rec.Harness, LaunchID: "launch-one", AgentSessionID: "native-one", CoordinationProtocol: 1,
		Timestamp: now.Add(time.Second), Event: "user-prompt-submit", CoordinationID: domain.CoordinationWorkDeliveryID(work.ID), ProviderTurnID: "turn-one", ConversationCheckpointOrigin: domain.ConversationCheckpointOriginCoordination}
	if err := m.ApplyActivitySignal(ctx, rec.ID, signal); err != nil {
		t.Fatal(err)
	}
	human := signal
	human.Timestamp = now.Add(3 * time.Second)
	human.CoordinationID = ""
	human.ProviderTurnID = "human-turn"
	human.LatestUserPrompt = "A newer human request"
	human.ConversationCheckpointOrigin = domain.ConversationCheckpointOriginHuman
	if err := m.ApplyActivitySignal(ctx, rec.ID, human); err != nil {
		t.Fatal(err)
	}
	// This Stop was retained during an outage, then recovered after newer input.
	signal.Event = "stop"
	signal.State = domain.ActivityIdle
	signal.Timestamp = now.Add(2 * time.Second)
	signal.FinalAssistantMessage = "Review complete"
	if err := m.ApplyActivitySignal(ctx, rec.ID, signal); err != nil {
		t.Fatal(err)
	}
	w, found, err := st.GetCoordinationWork(ctx, work.ID)
	if err != nil || !found || w.Outcome != "completed" || w.ResultExcerpt != "Review complete" || w.WakeState != "pending" {
		t.Fatal(w, err)
	}
	current, _, err := st.GetSession(ctx, rec.ID)
	if err != nil || current.Metadata.LatestUserPrompt != "A newer human request" || current.Activity.State != domain.ActivityActive || !current.Metadata.LatestUserPromptAt.Equal(human.Timestamp) {
		t.Fatal("late receipt replaced newer input", current, err)
	}
	if accepted, err := st.SemanticDeliveryAccepted(ctx, rec.ID, "launch-one", domain.CoordinationWorkDeliveryID(work.ID)); err != nil || !accepted {
		t.Fatal("permanent work admission receipt was lost", err)
	}
	if accepted, err := st.SemanticDeliveryAccepted(ctx, rec.ID, "different-launch", domain.CoordinationWorkDeliveryID(work.ID)); err != nil || accepted {
		t.Fatal("acceptance crossed runtime launch", err)
	}
}

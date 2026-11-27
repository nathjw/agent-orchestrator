package acp

import (
	"encoding/json"
	"io"
	"log/slog"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestGoalSessionMetadata(t *testing.T) {
	c := &conversation{log: slog.New(slog.NewTextHandler(io.Discard, nil)), events: make(chan ports.ChatEvent, 10)}
	c.sessionID, c.activeTurn = "session", "turn"
	update := acpsdk.SessionNotification{SessionId: "session", Update: acpsdk.SessionUpdate{SessionInfoUpdate: &acpsdk.SessionSessionInfoUpdate{Meta: map[string]any{"goal": map[string]any{"objective": "Ship", "status": "active"}}}}}
	if err := c.processUpdate(update); err != nil {
		t.Fatal(err)
	}
	event := <-c.events
	if event.ProviderTurnID != "" || event.Kind != ports.ChatEventActivityCompleted {
		t.Fatal(event)
	}
	update.SessionId = "other"
	if err := c.processUpdate(update); err == nil || len(c.events) != 0 {
		t.Fatal("accepted another session's goal")
	}
}

func TestGoalMetadataRequiresExplicitState(t *testing.T) {
	for _, meta := range []map[string]any{nil, {"title": "Goal complete"}, {"goal": map[string]any{"objective": "No status"}}, {"goal": "bad"}} {
		if _, ok := goalMetadataEvent(meta); ok {
			t.Fatalf("accepted malformed metadata: %v", meta)
		}
	}
	event, ok := goalMetadataEvent(map[string]any{"goal": map[string]any{"objective": "Ship the fix", "status": "active", "iterations": 2, "lastReason": "One test remains"}})
	if !ok || event.ProviderTurnID != "" {
		t.Fatal(event)
	}
	var detail struct {
		Goal domain.ConversationGoal `json:"goal"`
	}
	if json.Unmarshal(event.Detail, &detail) != nil || detail.Goal.Reason != "One test remains" || *detail.Goal.Rounds != 2 {
		t.Fatal(string(event.Detail))
	}
	cleared, ok := goalMetadataEvent(map[string]any{"goal": nil})
	if !ok || string(cleared.Detail) != `{"event":"goal.updated","goal":null}` {
		t.Fatal(cleared)
	}
}

func TestDSHGoalRequiresSuccessfulNativeReceipt(t *testing.T) {
	c := &conversation{harness: domain.HarnessDeepSeek}
	tool := &toolState{title: "create_goal", status: acpsdk.ToolCallStatusCompleted, content: []acpsdk.ToolCallContent{acpsdk.ToolContent(acpsdk.TextBlock(`{"goal":{"id":"g","revision":1,"objective":"Ship it","phase":"blocked","roundsStarted":3,"maxGoalRounds":12,"blockedReason":{"code":"missing_key","message":"API key required"}},"activation":"disarmed"}`))}}
	event, ok := c.dshGoalEvent(tool)
	if !ok {
		t.Fatal("missing DSH goal")
	}
	var detail struct {
		Goal domain.ConversationGoal `json:"goal"`
	}
	if json.Unmarshal(event.Detail, &detail) != nil || detail.Goal.Status != "blocked" || detail.Goal.Reason != "API key required" || detail.Goal.Activation != "disarmed" || *detail.Goal.Rounds != 3 {
		t.Fatal(string(event.Detail))
	}
	tool.status = acpsdk.ToolCallStatusFailed
	if _, ok := c.dshGoalEvent(tool); ok {
		t.Fatal("failed tool changed goal")
	}
	tool.status = acpsdk.ToolCallStatusInProgress
	if _, ok := c.dshGoalEvent(tool); ok {
		t.Fatal("pending tool changed goal")
	}
	tool.status = acpsdk.ToolCallStatusCompleted
	tool.title = "read_file"
	if _, ok := c.dshGoalEvent(tool); ok {
		t.Fatal("unrelated JSON changed goal")
	}
	tool.title = "get_goal"
	c.harness = domain.HarnessClaudeCode
	if _, ok := c.dshGoalEvent(tool); ok {
		t.Fatal("another harness changed DSH goal")
	}
}

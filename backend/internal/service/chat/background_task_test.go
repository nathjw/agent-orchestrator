package chat_test

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

// A watch can report output and stop after the launch turn is already settled.
// These facts must survive turn settlement and remain readable in snapshots.
func TestBackgroundTaskFactsOutliveTheirLaunchTurn(t *testing.T) {
	h := newHarness(t)
	h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "pt-1"},
		ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ProviderTurnID: "pt-1", ProviderItemID: "watch-start",
			ActivityKind: domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusCompleted,
			Summary: "Background task", Detail: []byte(`{"event":"claude.background_task","backgroundTask":{"id":"watch-1","status":"running"}}`)},
		ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "pt-1", TurnState: domain.TurnStateCompleted})
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateCompleted
	})
	h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ProviderItemID: "watch-stop",
		ActivityKind: domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusCompleted,
		Summary: "Background task", Detail: []byte(`{"event":"claude.background_task","backgroundTask":{"id":"watch-1","status":"stopped"},"output":"[Monitor stopped]"}`)})
	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return activityByItem(s, "watch-stop").Status == domain.ActivityStatusCompleted
	})
	if activityByItem(snapshot, "watch-start").Status != domain.ActivityStatusCompleted ||
		!strings.Contains(string(activityByItem(snapshot, "watch-stop").Detail), `"status":"stopped"`) {
		t.Fatal("background task facts were lost on turn completion")
	}
}

package chat_test

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/goaldetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestGoalPersistsAcrossTurnsAndPagesUntilExplicitlyChanged(t *testing.T) {
	h := newHarness(t)
	h.conv.emit(goaldetail.Event(&domain.ConversationGoal{Objective: "Ship the fix", Status: "active"}),
		ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "pt-1"},
		ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: "pt-1", ProviderItemID: "answer", Text: "First turn done"},
		ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "pt-1", TurnState: domain.TurnStateCompleted})
	snapshot := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return s.Goal != nil && len(s.Turns) == 1 && s.Turns[0].State == domain.TurnStateCompleted
	})
	if snapshot.Goal.Status != "active" {
		t.Fatal("turn completion settled the goal")
	}
	for _, before := range []int64{0, 2} {
		page, err := h.st.LoadConversationSnapshotRange(t.Context(), snapshot.Conversation.ID, before, snapshot.Conversation.LatestSequence, 1)
		if err != nil || page.Goal == nil || page.Goal.Objective != "Ship the fix" {
			t.Fatalf("goal missing from bounded page: %+v %v", page.Goal, err)
		}
	}
	api, err := h.svc.Snapshot(t.Context(), testSession)
	if err != nil || api.Goal == nil {
		t.Fatalf("service goal missing: %+v %v", api.Goal, err)
	}
	for _, status := range []string{"paused", "blocked", "complete"} {
		h.conv.emit(goaldetail.Event(&domain.ConversationGoal{Objective: "Ship the fix", Status: status}))
		h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return s.Goal != nil && s.Goal.Status == status })
	}
	cleared := goaldetail.Event(nil)
	h.conv.emit(cleared)
	h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
		return activityByItem(s, cleared.ProviderItemID).ID != "" && s.Goal == nil
	})
}

func TestGoalClearsAtProviderAndContextBoundaries(t *testing.T) {
	for _, boundary := range []string{"provider_switch", "context.reset"} {
		t.Run(boundary, func(t *testing.T) {
			h := newHarness(t)
			h.conv.emit(goaldetail.Event(&domain.ConversationGoal{Objective: "Old provider goal", Status: "active"}))
			h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return s.Goal != nil })
			h.conv.emit(ports.ChatEvent{Kind: ports.ChatEventActivityCompleted, ProviderItemID: "boundary", ActivityKind: domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusCompleted, Detail: []byte(`{"event":"` + boundary + `"}`)})
			h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
				return activityByItem(s, "boundary").ID != "" && s.Goal == nil
			})
			h.conv.emit(goaldetail.Event(&domain.ConversationGoal{Objective: "New provider goal", Status: "active"}))
			h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool {
				return s.Goal != nil && s.Goal.Objective == "New provider goal"
			})
		})
	}
}

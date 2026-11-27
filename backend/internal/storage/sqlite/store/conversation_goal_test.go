package store_test

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/goaldetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestGoalSnapshotDoesNotLeakAcrossProviderBranches(t *testing.T) {
	s, session, conversation := seededChatConversation(t)
	writeGoal := func(id, objective string) {
		t.Helper()
		event := goaldetail.Event(&domain.ConversationGoal{Objective: objective, Status: "active"})
		if err := s.UpsertActivity(t.Context(), conversation.ID, "", domain.ConversationActivity{ID: id, ProviderItemID: event.ProviderItemID, Kind: event.ActivityKind, Status: event.ActivityStatus, Detail: event.Detail}, testNow); err != nil {
			t.Fatal(err)
		}
	}
	writeGoal("root-goal", "Root objective")
	appendBranchPrompt(t, s, session, conversation, "generation-root", "a", "A")
	child := domain.ConversationBranch{ID: "goal-child", ConversationID: conversation.ID, SessionID: session.ID, ProviderConversationID: "thread-child", ParentBranchID: conversation.ActiveBranchID, ForkAfterSequence: 1, ProviderScopeID: "child-goal-scope"}
	if err := s.CreateConversationBranch(t.Context(), child, testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	activateTestBranch(t, s, session, conversation, child.ID, child.ProviderConversationID, "generation-child")
	page, err := s.LoadConversationSnapshotPage(t.Context(), conversation.ID, 0, 1)
	if err != nil || page.Goal != nil {
		t.Fatalf("inherited another provider's goal: %+v %v", page.Goal, err)
	}
	writeGoal("child-goal", "Child objective")
	page, err = s.LoadConversationSnapshotPage(t.Context(), conversation.ID, 0, 1)
	if err != nil || page.Goal == nil || page.Goal.Objective != "Child objective" {
		t.Fatal(page.Goal, err)
	}
	activateTestBranch(t, s, session, conversation, conversation.ActiveBranchID, "thread-root", "generation-root")
	page, err = s.LoadConversationSnapshotPage(t.Context(), conversation.ID, 0, 1)
	if err != nil || page.Goal == nil || page.Goal.Objective != "Root objective" {
		t.Fatalf("lost original branch goal: %+v %v", page.Goal, err)
	}
}

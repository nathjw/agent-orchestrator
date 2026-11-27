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

func TestGoalSnapshotResolvesNativeEditOwnership(t *testing.T) {
	for _, tc := range []struct {
		name, boundary string
		checkParent    bool
	}{
		{"inherit parent", "provider_switch", true},
		{"switch boundary", "provider_switch", false},
		{"reset boundary", "context.reset", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, session, conversation := seededChatConversation(t)
			write := func(id, detail string) {
				t.Helper()
				if err := s.UpsertActivity(t.Context(), conversation.ID, "", domain.ConversationActivity{ID: id, ProviderItemID: id, Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: []byte(detail)}, testNow); err != nil {
					t.Fatal(err)
				}
			}
			goal := func(id, objective string) {
				t.Helper()
				event := goaldetail.Event(&domain.ConversationGoal{Objective: objective, Status: "active"})
				write(id, string(event.Detail))
			}
			assertGoal := func(objective string) {
				t.Helper()
				page, err := s.LoadConversationSnapshotPage(t.Context(), conversation.ID, 0, 1)
				if err != nil {
					t.Fatal(err)
				}
				if objective == "" {
					if page.Goal != nil {
						t.Fatalf("resurrected goal: %+v", page.Goal)
					}
				} else if page.Goal == nil || page.Goal.Objective != objective {
					t.Fatalf("goal = %+v, want %q", page.Goal, objective)
				}
			}
			appendBranchPrompt(t, s, session, conversation, "generation-root", "a", "A")
			goal("root-goal", "Parent goal")
			appendBranchPrompt(t, s, session, conversation, "generation-root", "b", "B")
			parent := conversation.ActiveBranchID
			branch := func(id, scope string, edit bool) {
				t.Helper()
				rows, err := s.LoadConversationSnapshot(t.Context(), conversation.ID)
				if err != nil {
					t.Fatal(err)
				}
				b := domain.ConversationBranch{ID: id, ConversationID: conversation.ID, SessionID: session.ID, ProviderConversationID: "thread-" + id, ParentBranchID: parent, ForkAfterSequence: rows.Conversation.LatestSequence, ProviderScopeID: scope}
				if edit {
					b.ReplacedTurnID = "turn-b"
				}
				if err := s.CreateConversationBranch(t.Context(), b, testNow.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
				activateTestBranch(t, s, session, conversation, id, b.ProviderConversationID, "generation-"+id)
				parent = id
			}
			branch("edit-a", "", true)
			if tc.checkParent {
				assertGoal("Parent goal") // Raw '' inherits the root's effective scope.
			}
			goal("edit-goal", "Old edit goal")
			branch("provider-away", "scope-away", false)
			write("switch-away", `{"event":"provider_switch"}`)
			branch("provider-back", "scope-back", false)
			write("switch-back", `{"event":"`+tc.boundary+`"}`)
			branch("edit-back", "", true)
			assertGoal("") // Both edits store '', but their provider owners differ.
			goal("fresh-goal", "Current provider goal")
			branch("edit-again", "", true)
			assertGoal("Current provider goal")
		})
	}
}

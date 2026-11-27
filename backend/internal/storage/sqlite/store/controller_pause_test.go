package store_test

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestInterruptedControllerCleanupKeepsFailuresAndFencesReplacement(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	ctx := t.Context()
	for _, id := range []string{"failed", "running"} {
		created, err := s.AppendUserMessage(ctx, conversation, session, "gen-1", domain.ConversationMessage{
			ID: "message-" + id, Text: id, ClientMessageID: id, Origin: domain.MessageOriginHuman,
		}, id, histClock)
		if err != nil || !created {
			t.Fatalf("seed %s: %v %v", id, created, err)
		}
		if err := s.BindTurnToProvider(ctx, id, "provider-"+id, histClock); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SettleTurnByID(ctx, "failed", domain.TurnStateFailed, "actual provider failure", histClock); err != nil {
		t.Fatal(err)
	}
	if owned, err := s.CleanupOwnedControllerWork(ctx, session, conversation, "old-generation", true, histClock); err != nil || owned {
		t.Fatalf("stale interruption: %v %v", owned, err)
	}
	if turn, err := s.TurnByID(ctx, "running"); err != nil || turn.State != domain.TurnStateRunning {
		t.Fatalf("stale stop changed replacement work: %+v %v", turn, err)
	}
	for range 2 {
		if owned, err := s.CleanupOwnedControllerWork(ctx, session, conversation, "gen-1", true, histClock); err != nil || !owned {
			t.Fatalf("intentional interruption: %v %v", owned, err)
		}
	}
	if turn, err := s.TurnByID(ctx, "running"); err != nil || turn.State != domain.TurnStateInterrupted || turn.ErrorMessage != "" {
		t.Fatalf("interruption was recorded as a failure: %+v %v", turn, err)
	}
	if turn, err := s.TurnByID(ctx, "failed"); err != nil || turn.State != domain.TurnStateFailed || turn.ErrorMessage != "actual provider failure" {
		t.Fatalf("stop erased a real failure: %+v %v", turn, err)
	}
}

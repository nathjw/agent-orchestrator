package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestQueuedPromotionPrefixTransactions(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	ctx := context.Background()
	seedTurn(t, s, conversation, session, "active", "active request", histClock)
	for i, id := range []string{"a", "b", "c"} {
		if _, err := s.AppendUserMessage(ctx, conversation, session, "gen-1",
			domain.ConversationMessage{ID: "message-" + id, Text: id, ClientMessageID: id, Origin: domain.MessageOriginHuman}, id, histClock.Add(time.Duration(i+1)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ReserveQueuedTurnsForPromotion(ctx, conversation, "missing", histClock.Add(time.Minute)); err == nil {
		t.Fatal("reserved a prefix for a missing selection")
	}
	batch, err := s.ListQueuedBatch(ctx, conversation, 0)
	if err != nil || len(batch) != 3 {
		t.Fatalf("missing selection consumed queue: %+v, %v", batch, err)
	}
	batch, err = s.ReserveQueuedTurnsForPromotion(ctx, conversation, "b", histClock.Add(time.Minute))
	if err != nil || len(batch) != 2 || batch[0].TurnID != "a" || batch[1].TurnID != "b" {
		t.Fatalf("reserved prefix: %+v, %v", batch, err)
	}
	activity := domain.ConversationActivity{ID: "promoted", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Summary: "steered b", Detail: []byte(`{"event":"steer","sourceTurnId":"b"}`)}
	// A later source failing its compare-and-set rolls back earlier completions
	// and the activity. No partial delivered prefix can become visible.
	if err := s.CompleteQueuedTurnsPromotion(ctx, conversation, []string{"a", "missing"}, "provider-active", activity, histClock.Add(time.Minute)); err == nil {
		t.Fatal("completed a batch with a missing source")
	}
	for _, id := range []string{"a", "b"} {
		turn, err := s.TurnByID(ctx, id)
		if err != nil || turn.State != domain.TurnStateQueued {
			t.Fatalf("partial completion: %+v, %v", turn, err)
		}
	}
	snapshot, err := s.LoadConversationSnapshot(ctx, conversation)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range snapshot.Activities {
		if row.ID == activity.ID {
			t.Fatal("failed completion left a visible steer activity")
		}
	}
	if err := s.ReleaseQueuedBatch(ctx, conversation, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	batch, err = s.ListQueuedBatch(ctx, conversation, 0)
	if err != nil || len(batch) != 3 || batch[0].TurnID != "a" || batch[1].TurnID != "b" || batch[2].TurnID != "c" {
		t.Fatalf("restored queue: %+v, %v", batch, err)
	}
}

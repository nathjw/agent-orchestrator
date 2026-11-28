package store_test

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestCooperativePauseQueueCompletionWaitsForFinalPublication(t *testing.T) {
	for _, final := range []string{"resumed", "cancelled"} {
		t.Run(final, func(t *testing.T) {
			s, session, _ := conversationFixture(t)
			ctx := t.Context()
			p, err := s.ReserveCooperativePause(ctx, domain.CooperativePause{ID: "publish-fence", CallerSessionID: "requester", TargetSessionID: session, Checkpoint: "Before publishing", Reason: "Wait", CreatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			p.State, p.UpdatedAt = final, time.Now()
			if err := s.TransitionCooperativePause(ctx, p, "requested"); err != nil {
				t.Fatal(err)
			}
			if active, err := s.CooperativePauseActive(ctx, session); err != nil || !active {
				t.Fatal("queue completed before the final transition was published", active, err)
			}
			if err := s.PublishCooperativePause(ctx, p.ID, final); err != nil {
				t.Fatal(err)
			}
			if active, err := s.CooperativePauseActive(ctx, session); err != nil || active {
				t.Fatal("published release kept the queue blocked", active, err)
			}
		})
	}
}

func TestCooperativePauseQueueRetainsAutomationAndAllowsHumanAndExactResume(t *testing.T) {
	s, session, conv := conversationFixture(t)
	ctx := t.Context()
	p, err := s.ReserveCooperativePause(ctx, domain.CooperativePause{ID: "pause-1", CallerSessionID: "requester", TargetSessionID: session, Checkpoint: "Before publishing", Reason: "Wait", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	p.State = "acknowledged"
	p.UpdatedAt = time.Now()
	if err := s.TransitionCooperativePause(ctx, p, "requested"); err != nil {
		t.Fatal(err)
	}
	appendInput := func(id, key string, origin domain.MessageOrigin) {
		t.Helper()
		if _, err := s.AppendUserMessage(ctx, conv, session, "gen-1", domain.ConversationMessage{ID: "msg-" + id, Text: id, ClientMessageID: key, Origin: origin}, id, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	appendInput("automation", "work:ordinary", domain.MessageOriginAutomation)
	appendInput("human", "human", domain.MessageOriginHuman)
	for _, claim := range []bool{false, true} {
		var batch []domain.QueuedTurn
		if claim {
			batch, err = s.ClaimQueuedBatch(ctx, conv, false, 0, time.Now())
		} else {
			batch, err = s.ListQueuedBatch(ctx, conv, 0)
		}
		if err != nil || len(batch) != 1 || batch[0].TurnID != "human" {
			t.Fatal("pause leaked automation or hid human input", batch, err)
		}
	}
	p.State = "resuming"
	if err := s.TransitionCooperativePause(ctx, p, "acknowledged"); err != nil {
		t.Fatal(err)
	}
	key := domain.CoordinationWorkDeliveryID(domain.PauseDeliveryID(p.ID, "resume"))
	appendInput("resume", key, domain.MessageOriginAutomation)
	batch, err := s.ClaimQueuedBatch(ctx, conv, true, 0, time.Now())
	if err != nil || len(batch) != 1 || batch[0].TurnID != "resume" {
		t.Fatal("resume did not bypass held automation", batch, err)
	}
	p.State = "resumed"
	if err := s.TransitionCooperativePause(ctx, p, "resuming"); err != nil {
		t.Fatal(err)
	}
	batch, err = s.ListQueuedBatch(ctx, conv, 0)
	if err != nil || len(batch) != 1 || batch[0].TurnID != "automation" {
		t.Fatal("release lost retained input", batch, err)
	}
}

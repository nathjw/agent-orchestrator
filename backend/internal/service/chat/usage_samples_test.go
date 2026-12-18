package chat

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type usageSampleStore struct {
	Store
	samples []domain.ConversationUsageSample
}

func (s *usageSampleStore) RecordConversationUsageSample(_ context.Context, sample domain.ConversationUsageSample) error {
	s.samples = append(s.samples, sample)
	return nil
}

func TestUsageSampleCounterEpochSurvivesControllerReplacement(t *testing.T) {
	s := &usageSampleStore{}
	c := &Controller{store: s, sessionID: "lead", harness: domain.HarnessClaudeCode, generation: "controller-one", conversation: domain.ConversationRecord{ID: "conversation"}, now: time.Now, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	amount := 0.5
	u := domain.ConversationUsage{ContextUsed: 1234, ContextWindow: 1000000, Cost: &amount, Currency: "USD"}
	event := ports.ChatUsage{ContextKnown: true, SourceEpoch: "claude-sdk:one", Cost: &amount}
	c.recordUsageSample(t.Context(), event, u)
	c.generation = "controller-two"
	c.recordUsageSample(t.Context(), event, u)
	if len(s.samples) != 2 || s.samples[0].ID != s.samples[1].ID || !s.samples[1].EpochKnown {
		t.Fatal("daemon replacement duplicated the same counter reading", s.samples)
	}
	event.SourceEpoch = "claude-sdk:two"
	c.recordUsageSample(t.Context(), event, u)
	if s.samples[1].ID == s.samples[2].ID {
		t.Fatal("new provider counter lifetime was lost")
	}
	c.reviewID = "review"
	c.recordUsageSample(t.Context(), event, u)
	if s.samples[3].Owner != domain.ReviewConversationOwner("review") {
		t.Fatal("reviewer charged to lead", s.samples[3])
	}
}

func TestUsageSampleFollowsActiveClaudeTurn(t *testing.T) {
	s := &usageSampleStore{}
	c := &Controller{store: s, harness: domain.HarnessClaudeCode, sendingTurnID: "earlier-send", now: time.Now}
	c.restoreLiveTurnOwnership([]domain.ConversationTurn{{ID: "queue-head", ProviderTurnID: "p", State: domain.TurnStateRunning}})
	c.recordUsageSample(t.Context(), ports.ChatUsage{}, domain.ConversationUsage{})
	c.usageTurnID = ""
	c.recordUsageSample(t.Context(), ports.ChatUsage{}, domain.ConversationUsage{})
	if s.samples[0].TurnID != "queue-head" || s.samples[1].TurnID != "" {
		t.Fatalf("wrong usage owner: %+v", s.samples)
	}
}

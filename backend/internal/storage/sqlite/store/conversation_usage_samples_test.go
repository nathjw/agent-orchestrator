package store_test

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestMeasuredUsageSamplesPreserveHistoryAndOwnerScope(t *testing.T) {
	s, session, conversation := seededChatConversation(t)
	before, err := s.LoadConversationSnapshot(t.Context(), conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	amount := 0.25
	sample := domain.ConversationUsageSample{ID: "point-one", ConversationID: conversation.ID, Owner: domain.SessionConversationOwner(session.ID), Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen-one", SourceEpoch: "claude-sdk:query-one", EpochKnown: true, SampledAt: testNow, ContextReported: true, CostReported: true,
		Usage: domain.ConversationUsage{ContextUsed: 5000, ContextWindow: 1000000, Cost: &amount, Currency: "USD"}, ContextDetails: json.RawMessage(`{"categories":[{"name":"Messages","tokens":5000}]}`)}
	if err := s.RecordConversationUsageSample(t.Context(), sample); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordConversationUsageSample(t.Context(), sample); err != nil {
		t.Fatal(err)
	}
	sample.ID = "point-two"
	sample.SampledAt = sample.SampledAt.Add(time.Second)
	sample.Usage.ContextUsed = 2000
	sample.ContextDetails = nil
	sample.CostReported = false
	if err := s.RecordConversationUsageSample(t.Context(), sample); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ConversationUsageSamples(t.Context(), conversation.ID, sample.Owner, 100)
	if err != nil || len(rows) != 2 || rows[0].ID != "point-two" || !rows[0].EpochKnown || rows[0].Usage.Cost == nil || *rows[0].Usage.Cost != amount || rows[0].CostReported {
		t.Fatal(rows, err)
	}
	if rows, err := s.ConversationUsageSamples(t.Context(), conversation.ID, domain.ReviewConversationOwner(string(session.ID)), 100); err != nil || len(rows) != 0 {
		t.Fatal("cross-owner read", rows, err)
	}
	latest, found, err := s.LatestContextDetails(t.Context(), conversation.ID, sample.Owner)
	if err != nil || !found || latest.ID != "point-one" || !json.Valid(latest.ContextDetails) {
		t.Fatal(latest, found, err)
	}
	after, err := s.LoadConversationSnapshot(t.Context(), conversation.ID)
	if err != nil || after.Conversation.LatestSequence != before.Conversation.LatestSequence || len(after.Activities) != len(before.Activities) {
		t.Fatal("usage created visible work", after, err)
	}
	for _, value := range []float64{-1, math.NaN(), math.Inf(1)} {
		sample.ID = "invalid"
		sample.Usage.Cost = &value
		if err := s.RecordConversationUsageSample(t.Context(), sample); err == nil {
			t.Fatal("accepted invalid measurement", value)
		}
	}
}

func TestOwnerCostsKeepOneCumulativeNativeTotalAcrossResumedQueries(t *testing.T) {
	s, session, conversation := seededChatConversation(t)
	for i, reading := range []struct {
		epoch  string
		known  bool
		amount float64
	}{{"", false, 100}, {"claude-sdk:a", true, 1}, {"claude-sdk:a", true, 2}, {"claude-sdk:a", true, 1.5}, {"claude-sdk:b", true, 2.25}} {
		amount := reading.amount
		err := s.RecordConversationUsageSample(t.Context(), domain.ConversationUsageSample{ID: fmt.Sprint(i), ConversationID: conversation.ID, Owner: domain.SessionConversationOwner(session.ID), ControllerGeneration: "gen", Harness: domain.HarnessClaudeCode, SampledAt: testNow.Add(time.Duration(i) * time.Second), SourceEpoch: reading.epoch, EpochKnown: reading.known, CostReported: true, Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"}})
		if err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.InspectionOwnerCosts(t.Context())
	if err != nil || len(rows) != 1 || rows[0].Amount != 2.25 || !rows[0].EpochsKnown {
		t.Fatalf("cumulative counters doubled: %+v %v", rows, err)
	}
}

func TestChatCostReadings(t *testing.T) {
	s, session, conversation := seededChatConversation(t)
	seedBranchTurns(t, s, session, conversation)
	if err := s.BindTurnToProvider(t.Context(), "turn-2", "provider-turn-2", testNow.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	owner := domain.SessionConversationOwner(session.ID)
	for i := 0; i < 5; i++ {
		amount := float64(i + 1)
		sample := domain.ConversationUsageSample{ID: fmt.Sprint(i), ConversationID: conversation.ID, Owner: owner, BranchID: conversation.ActiveBranchID, TurnID: fmt.Sprintf("turn-%d", i+1), Harness: domain.HarnessClaudeCode, SampledAt: testNow.Add(time.Minute * time.Duration(i)), CostReported: true, Usage: domain.ConversationUsage{Currency: "USD", Cost: &amount}}
		switch i {
		case 2:
			sample.CostReported = false
		case 3:
			sample.Owner = domain.ReviewConversationOwner(owner.ID)
		case 4:
			sample.Usage.Currency = "EUR"
		}
		if err := s.RecordConversationUsageSample(t.Context(), sample); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ChatCostReadings(t.Context(), conversation.ID, owner)
	if err != nil || len(rows) != 2 || rows[0].PreviousID != "turn-1" || !rows[1].RootBranch || !rows[1].StartedAt.Equal(testNow) || rows[0].USD != 2 || rows[1].USD != 1 {
		t.Fatalf("%+v %v", rows, err)
	}
}

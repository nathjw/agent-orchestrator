package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// RecordConversationUsageSample retains measured inspection facts without
// minting a conversation position or reporting that the agent did more work.
func (s *Store) RecordConversationUsageSample(ctx context.Context, sample domain.ConversationUsageSample) error {
	if sample.ID == "" || sample.Owner.ID == "" || sample.SampledAt.IsZero() {
		return errors.New("usage sample is missing its observation identity")
	}
	u := sample.Usage
	if u.ContextUsed < 0 || u.ContextWindow < 0 || u.InputTokens < 0 || u.OutputTokens < 0 || u.CachedTokens < 0 || u.TotalTokens < 0 {
		return errors.New("usage sample has negative token counts")
	}
	if u.Cost != nil && (math.IsNaN(*u.Cost) || math.IsInf(*u.Cost, 0) || *u.Cost < 0) {
		return errors.New("usage sample has invalid cost")
	}
	details := sql.NullString{}
	if len(sample.ContextDetails) > 0 && len(sample.ContextDetails) <= 256<<10 && json.Valid(sample.ContextDetails) {
		details = sql.NullString{String: string(sample.ContextDetails), Valid: true}
	}
	_, unlock := s.conversationWriter(ctx)
	defer unlock()
	return s.inTx(ctx, "record conversation usage", func(q *gen.Queries) error {
		err := q.InsertConversationUsageSample(ctx, gen.InsertConversationUsageSampleParams{
			ID: sample.ID, ConversationID: sample.ConversationID, OwnerKind: string(sample.Owner.Kind), OwnerID: sample.Owner.ID,
			BranchID: sample.BranchID, TurnID: sample.TurnID, ControllerGeneration: sample.ControllerGeneration,
			Harness: string(sample.Harness), ModelID: sample.ModelID, SampledAt: sample.SampledAt.UTC(), SourceEpoch: sample.SourceEpoch,
			EpochKnown: boolInt(sample.EpochKnown), ContextReported: boolInt(sample.ContextReported), CostReported: boolInt(sample.CostReported),
			ContextUsed: u.ContextUsed, ContextWindow: u.ContextWindow, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CachedTokens: u.CachedTokens, TotalTokens: u.TotalTokens,
			Cost: nullableCost(u.Cost), Currency: u.Currency, ContextDetailsJson: details,
		})
		if err != nil {
			return fmt.Errorf("record usage observation: %w", err)
		}
		if sample.CostReported && u.Cost != nil && u.Currency == "USD" {
			return observeOwnerGroup(ctx, q, string(sample.Owner.Kind), sample.Owner.ID)
		}
		return nil
	})
}

// ConversationUsageSamples returns newest-first bounded measured readings.
func (s *Store) ConversationUsageSamples(ctx context.Context, conversationID string, owner domain.ConversationOwner, limit int64) ([]domain.ConversationUsageSample, error) {
	if limit <= 0 || limit > 10000 {
		limit = 10000
	}
	rows, err := s.qr.ListConversationUsageSamples(ctx, gen.ListConversationUsageSamplesParams{ConversationID: conversationID, OwnerKind: string(owner.Kind), OwnerID: owner.ID, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ConversationUsageSample, 0, len(rows))
	for _, row := range rows {
		out = append(out, usageSampleFromRow(row))
	}
	return out, nil
}

// LatestContextDetails reads the provider's last measured category breakdown.
func (s *Store) LatestContextDetails(ctx context.Context, conversationID string, owner domain.ConversationOwner) (domain.ConversationUsageSample, bool, error) {
	row, err := s.qr.LatestConversationContextDetails(ctx, gen.LatestConversationContextDetailsParams{ConversationID: conversationID, OwnerKind: string(owner.Kind), OwnerID: owner.ID})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConversationUsageSample{}, false, nil
	}
	if err != nil {
		return domain.ConversationUsageSample{}, false, err
	}
	return usageSampleFromRow(row), true, nil
}

func usageSampleFromRow(row gen.ConversationUsageSample) domain.ConversationUsageSample {
	u := domain.ConversationUsage{ContextUsed: row.ContextUsed, ContextWindow: row.ContextWindow, InputTokens: row.InputTokens, OutputTokens: row.OutputTokens, CachedTokens: row.CachedTokens, TotalTokens: row.TotalTokens, Currency: row.Currency}
	if row.Cost.Valid {
		cost := row.Cost.Float64
		u.Cost = &cost
	}
	return domain.ConversationUsageSample{ID: row.ID, ConversationID: row.ConversationID, Owner: domain.ConversationOwner{Kind: domain.ConversationOwnerKind(row.OwnerKind), ID: row.OwnerID},
		BranchID: row.BranchID, TurnID: row.TurnID, ControllerGeneration: row.ControllerGeneration, Harness: domain.AgentHarness(row.Harness), ModelID: row.ModelID,
		SampledAt: row.SampledAt, SourceEpoch: row.SourceEpoch, EpochKnown: row.EpochKnown != 0, ContextReported: row.ContextReported != 0, CostReported: row.CostReported != 0, Usage: u, ContextDetails: json.RawMessage(row.ContextDetailsJson.String)}
}

// InspectionOwnerCosts batches recorded USD readings without waking providers.
func (s *Store) InspectionOwnerCosts(ctx context.Context) ([]domain.InspectionOwnerCost, error) {
	rows, err := s.qr.ListInspectionOwnerCosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.InspectionOwnerCost, 0, len(rows))
	for _, row := range rows {
		amount := row.Amount
		if math.IsNaN(amount) || math.IsInf(amount, 0) || amount < 0 {
			return nil, errors.New("invalid recorded cost aggregate")
		}
		out = append(out, domain.InspectionOwnerCost{Owner: domain.ConversationOwner{Kind: domain.ConversationOwnerKind(row.OwnerKind), ID: row.OwnerID}, NativeID: row.NativeID, Amount: amount, EpochsKnown: row.EpochsKnown != 0})
	}
	return out, nil
}

// ChatCostReadings returns the newest Claude readings first, without context payloads.
func (s *Store) ChatCostReadings(ctx context.Context, conversationID string, owner domain.ConversationOwner) ([]domain.ChatCostReading, error) {
	rows, err := s.qr.ListChatCostReadings(ctx, gen.ListChatCostReadingsParams{
		ConversationID: conversationID, OwnerKind: string(owner.Kind), OwnerID: owner.ID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ChatCostReading, len(rows))
	for i, r := range rows {
		out[i] = domain.ChatCostReading{BranchID: r.BranchID, TurnID: r.TurnID, PreviousID: r.PreviousID, RootBranch: r.RootBranch != 0, StartedAt: r.StartedAt.Time, SampledAt: r.SampledAt, USD: r.Cost.Float64}
	}
	return out, nil
}

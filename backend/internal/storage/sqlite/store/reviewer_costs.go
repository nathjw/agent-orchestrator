package store

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// ListReviewUsageBindings pages retained terminal-review native identities.
func (s *Store) ListReviewUsageBindings(ctx context.Context, after, limit int64) ([]domain.ReviewUsageBinding, error) {
	rows, err := s.qr.ListReviewUsageBindings(ctx, gen.ListReviewUsageBindingsParams{ID: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReviewUsageBinding, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.ReviewUsageBinding{ID: r.ID, ReviewID: r.ReviewID, Harness: domain.AgentHarness(r.Harness), NativeID: r.NativeID, Cursor: r.Cursor})
	}
	return out, nil
}

// ApplyReviewReportedCosts atomically saves provider facts and scan progress.
// Replays and rescans can enrich a late price without counting an event twice.
func (s *Store) ApplyReviewReportedCosts(ctx context.Context, bindingID, cursor int64, events []domain.ReviewReportedCost) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "review reported costs", func(q *gen.Queries) error {
		for _, event := range events {
			if event.EventKey == "" || event.CostNanos < 0 {
				return fmt.Errorf("invalid reported review cost")
			}
			if err := q.UpsertReviewReportedCost(ctx, gen.UpsertReviewReportedCostParams{BindingID: bindingID, EventKey: event.EventKey, CostNanos: event.CostNanos}); err != nil {
				return err
			}
		}
		if len(events) > 0 {
			id, err := q.ReviewUsageOwner(ctx, bindingID)
			if err != nil {
				return err
			}
			if err = observeOwnerGroup(ctx, q, "review", id); err != nil {
				return err
			}
		}
		return q.SetReviewUsageCursor(ctx, gen.SetReviewUsageCursorParams{ID: bindingID, Cursor: cursor})
	})
}

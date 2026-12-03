package usage

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type reviewCostStore interface {
	ListReviewUsageBindings(context.Context, int64, int64) ([]domain.ReviewUsageBinding, error)
	ApplyReviewReportedCosts(context.Context, int64, int64, []domain.ReviewReportedCost) error
}
type reviewCostPaths interface {
	ReviewUsagePath(context.Context, domain.ReviewUsageBinding) (string, error)
}

// ReviewerCosts reads bounded batches from retained terminal-review identities.
// It uses the native parsers' reported prices, never the pricing catalog.
type ReviewerCosts struct {
	store reviewCostStore
	paths reviewCostPaths
	mu    sync.Mutex
	after int64
}

// NewReviewerCosts connects durable review identities to validated provider paths.
func NewReviewerCosts(store reviewCostStore, paths reviewCostPaths) *ReviewerCosts {
	return &ReviewerCosts{store: store, paths: paths}
}

// Reconcile advances one bounded batch and keeps failed owners eligible for retry.
func (r *ReviewerCosts) Reconcile(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	const batch = 64
	rows, err := r.store.ListReviewUsageBindings(ctx, r.after, batch)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		r.after = 0
		return nil
	}
	var failures []error
	for _, binding := range rows {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(failures, err)...)
		}
		r.after = binding.ID
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := r.read(readCtx, binding)
		cancel()
		if err != nil {
			failures = append(failures, fmt.Errorf("review %s reported costs: %w", binding.ReviewID, err))
		}
	}
	if len(rows) < batch {
		r.after = 0
	}
	return errors.Join(failures...)
}
func (r *ReviewerCosts) read(ctx context.Context, binding domain.ReviewUsageBinding) error {
	path, err := r.paths.ReviewUsagePath(ctx, binding)
	if err != nil || path == "" {
		return err
	}
	const limit = 1000
	var records []jsonlRecord
	var parsed parseResult
	source := domain.UsageSourceContext{NativeRootID: binding.NativeID}
	switch binding.Harness {
	case domain.HarnessGrok:
		records, err = readGrokTurns(ctx, path, binding.NativeID, binding.Cursor, limit)
		if err == nil {
			parseGrok(source, records, &parsed)
		}
	case domain.HarnessOpenCode:
		db, openErr := openSQLiteUsageDB(ctx, path)
		if openErr != nil {
			return openErr
		}
		defer func() { _ = db.Close() }()
		records, err = readOpenCodeSteps(ctx, db, binding.NativeID, binding.Cursor, limit)
		if err == nil {
			parseOpenCode(source, records, &parsed)
		}
	default:
		return fmt.Errorf("unsupported review usage harness %q", binding.Harness)
	}
	if err != nil {
		return err
	}
	var events []domain.ReviewReportedCost
	for _, event := range parsed.Events {
		if (event.Costs.PricingVersion == grokPricingVersion || event.Costs.PricingVersion == openCodePricingVersion) && event.Costs.EstimatedCostNanos != nil {
			events = append(events, domain.ReviewReportedCost{EventKey: event.SourceEventKey, CostNanos: *event.Costs.EstimatedCostNanos})
		}
	}
	// After reaching the end, revisit earlier events for prices reported late.
	cursor := int64(0)
	if len(records) == limit {
		cursor = records[len(records)-1].Offset
	}
	return r.store.ApplyReviewReportedCosts(ctx, binding.ID, cursor, events)
}

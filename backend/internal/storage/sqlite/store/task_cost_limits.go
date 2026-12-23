package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func budgetFromRow(r gen.TaskCostLimit) domain.TaskCostLimit {
	b := domain.TaskCostLimit{TaskID: domain.SessionID(r.TaskID), ReportedCostUSD: r.ReportedCostUsd, Reached: r.Reached, StopPending: r.StopPending, Revision: r.Revision}
	if r.MaxCostUsd.Valid {
		v := r.MaxCostUsd.Int64
		b.MaxCostUSD = &v
	}
	return b
}

// TaskCostLimit reads a task's budget without admitting agent execution.
func (s *Store) TaskCostLimit(ctx context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	rec, found, err := s.GetSession(ctx, id)
	if err != nil {
		return domain.TaskCostLimit{}, err
	}
	if !found {
		return domain.TaskCostLimit{}, sql.ErrNoRows
	}
	if rec.Kind == domain.KindOrchestrator {
		return domain.TaskCostLimit{}, errors.New("cost limits require a task")
	}
	if rec.TaskParentID != "" {
		id = rec.TaskParentID
	}
	b, err := s.ShutdownBudget(ctx, id)
	if err != nil {
		return b, err
	}
	b.ReportedCostUSD, err = reportedTaskCost(ctx, s.qr, id)
	return b, err
}

// ShutdownBudget reads persisted intent even if a usage source is unavailable.
func (s *Store) ShutdownBudget(ctx context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	b := domain.TaskCostLimit{TaskID: id}
	row, err := s.qr.GetTaskCostLimit(ctx, id)
	if err == nil {
		b = budgetFromRow(row)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return b, err
	}
	g, err := s.qr.GroupForTask(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return b, err
	}
	b.GroupReached, b.GroupResumeRequired = g.CostHeld, g.ResumeRequired
	b.GroupStopID, err = s.qr.PendingGroupStop(ctx, string(id))
	return b, err
}

// SetTaskCostLimit changes user policy atomically with the current cost check.
func (s *Store) SetTaskCostLimit(ctx context.Context, id domain.SessionID, limit *int64) (domain.TaskCostLimit, error) {
	if err := domain.ValidateMaxCost(limit); err != nil {
		return domain.TaskCostLimit{}, err
	}
	return taskPolicyWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (domain.TaskCostLimit, error) {
		rec, err := q.GetSession(ctx, id)
		if err != nil {
			return domain.TaskCostLimit{}, err
		}
		if rec.TaskParentID.Valid || rec.Kind != domain.KindWorker {
			return domain.TaskCostLimit{}, errors.New("edit the root task's cost limit")
		}
		v := sql.NullInt64{}
		if limit != nil {
			v = sql.NullInt64{Int64: *limit, Valid: true}
		}
		if err := q.SetTaskCostLimit(ctx, gen.SetTaskCostLimitParams{TaskID: string(id), MaxCostUsd: v}); err != nil {
			return domain.TaskCostLimit{}, err
		}
		cost, err := reportedTaskCost(ctx, q, id)
		if err != nil {
			return domain.TaskCostLimit{}, err
		}
		if _, err = q.ObserveTaskCostLimit(ctx, gen.ObserveTaskCostLimitParams{TaskID: string(id), Cost: cost}); err != nil {
			return domain.TaskCostLimit{}, err
		}
		if err := q.ClearTaskCostHold(ctx, string(id)); err != nil {
			return domain.TaskCostLimit{}, err
		}
		row, err := q.GetTaskCostLimit(ctx, id)
		if err != nil {
			return domain.TaskCostLimit{}, err
		}
		b := budgetFromRow(row)
		g, err := q.GroupForTask(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return b, nil
		}
		b.GroupReached, b.GroupResumeRequired = g.CostHeld, g.ResumeRequired
		return b, err
	})
}

// ReconcileTaskCostLimits persists holds before any shutdown effect starts.
func (s *Store) ReconcileTaskCostLimits(ctx context.Context) ([]domain.TaskCostLimit, error) {
	rows, err := s.qr.ListTaskCostLimits(ctx)
	if err != nil {
		return nil, err
	}
	out, groupErr := s.reconcileGroupLimits(ctx)
	failures := []error{groupErr}
	for _, row := range rows {
		b, err := taskCostWrite(ctx, s, domain.SessionID(row.TaskID), func(ctx context.Context, q *gen.Queries) (domain.TaskCostLimit, error) {
			cost, err := reportedTaskCost(ctx, q, domain.SessionID(row.TaskID))
			if err != nil {
				return domain.TaskCostLimit{}, err
			}
			r, err := q.ObserveTaskCostLimit(ctx, gen.ObserveTaskCostLimitParams{TaskID: row.TaskID, Cost: cost})
			return budgetFromRow(r), err
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("task %s budget: %w", row.TaskID, err))
			continue
		}
		if b.Reached {
			out = append(out, b)
		}
	}
	return out, errors.Join(failures...)
}

// ConfirmTaskCostStop retains the hold after successful shutdown.
func (s *Store) ConfirmTaskCostStop(ctx context.Context, b domain.TaskCostLimit) error {
	_, err := taskCostWrite(ctx, s, b.TaskID, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		if b.GroupStopID != "" {
			pending, err := q.PendingGroupStop(ctx, string(b.TaskID))
			if err != nil {
				return struct{}{}, err
			}
			if pending == b.GroupStopID {
				now := time.Now().UTC()
				if err := q.RecordWorkQueueTaskHold(ctx, gen.RecordWorkQueueTaskHoldParams{TaskID: string(b.TaskID), OperationID: b.GroupStopID, Now: now}); err != nil {
					return struct{}{}, err
				}
				if err := q.RecordBudgetStoppedAgents(ctx, gen.RecordBudgetStoppedAgentsParams{TaskID: b.TaskID, BreachID: b.GroupStopID}); err != nil {
					return struct{}{}, err
				}
				if err := interruptStoppedTask(ctx, q, b.TaskID, now); err != nil {
					return struct{}{}, err
				}
			}
			if err := q.ConfirmGroupStop(ctx, gen.ConfirmGroupStopParams{TaskID: string(b.TaskID), BreachID: b.GroupStopID}); err != nil {
				return struct{}{}, err
			}
		}
		if !b.StopPending {
			return struct{}{}, nil
		}
		return struct{}{}, q.ConfirmTaskCostStop(ctx, gen.ConfirmTaskCostStopParams{TaskID: string(b.TaskID), Revision: b.Revision})
	})
	return err
}

// HarnessCostSettings defaults every supported harness to counting reported USD.
func (s *Store) HarnessCostSettings(ctx context.Context) ([]domain.HarnessCostSetting, error) {
	rows, err := s.qr.ListHarnessCostSettings(ctx)
	if err != nil {
		return nil, err
	}
	out := []domain.HarnessCostSetting{}
	for _, r := range rows {
		out = append(out, domain.HarnessCostSetting{Harness: domain.AgentHarness(r.Harness), CountsTowardsLimit: r.CountsTowardsLimit})
	}
	return out, nil
}

// SetHarnessCostSetting saves a host-local reported-cost inclusion policy.
func (s *Store) SetHarnessCostSetting(ctx context.Context, h domain.AgentHarness, counts bool) error {
	if !h.IsKnown() {
		return errors.New("unknown harness")
	}
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "update harness counting", func(q *gen.Queries) error {
		if err := q.SetHarnessCostSetting(ctx, gen.SetHarnessCostSettingParams{Harness: string(h), CountsTowardsLimit: counts}); err != nil {
			return err
		}
		groups, err := q.ListBudgetGroups(ctx)
		if err != nil {
			return err
		}
		for _, g := range groups {
			if err := observeGroup(ctx, q, g); err != nil {
				return err
			}
		}
		return nil
	})
}

func reportedTaskCost(ctx context.Context, q *gen.Queries, id domain.SessionID) (float64, error) {
	costs, err := reportedTaskCosts(ctx, q, []domain.SessionID{id})
	if err != nil {
		return 0, err
	}
	return reportedUSD(costs[id].amount)
}

type taskCost struct {
	amount   *big.Rat
	excluded []string
}

// Convert only the final sum to the storage/API representation. A total
// just below a whole-dollar cap must stay below it even when the nearest
// float would round up to the cap.
func reportedUSD(amount *big.Rat) (float64, error) {
	if amount == nil {
		return 0, nil
	}
	usd, exact := amount.Float64()
	if math.IsInf(usd, 0) {
		return 0, errors.New("invalid reported cost")
	}
	if !exact && usd == math.Trunc(usd) && amount.Cmp(new(big.Rat).SetFloat64(usd)) < 0 {
		usd = math.Nextafter(usd, 0)
	}
	return usd, nil
}

// Policy checks and group reads share the same owner expansion, eligibility
// and native-source reconciliation. Bind arrays as JSON to keep both query
// count and parameter count constant across arbitrarily large projects.
func reportedTaskCosts(ctx context.Context, q *gen.Queries, ids []domain.SessionID) (map[domain.SessionID]taskCost, error) {
	costs := make(map[domain.SessionID]taskCost, len(ids))
	if len(ids) == 0 {
		return costs, nil
	}
	settings, err := q.ListHarnessCostSettings(ctx)
	if err != nil {
		return nil, err
	}
	excluded := map[string]bool{}
	for _, r := range settings {
		excluded[r.Harness] = !r.CountsTowardsLimit
	}

	roots, _ := json.Marshal(ids)
	owners, err := q.TaskCostOwners(ctx, string(roots))
	if err != nil {
		return nil, err
	}
	sessions, reviews := map[string]domain.SessionID{}, map[string]domain.SessionID{}
	for _, o := range owners {
		sessions[string(o.ID)] = domain.SessionID(o.RootID)
		if o.ReviewID.Valid {
			reviews[o.ReviewID.String] = domain.SessionID(o.RootID)
		}
	}
	sessionIDs, _ := json.Marshal(slices.Collect(maps.Keys(sessions)))
	reviewIDs, _ := json.Marshal(slices.Collect(maps.Keys(reviews)))
	samples, err := q.TaskReportedConversationCosts(ctx, gen.TaskReportedConversationCostsParams{Sessions: string(sessionIDs), Reviews: string(reviewIDs)})
	if err != nil {
		return nil, err
	}
	// The same native source can be exposed by Chat and transcript ingestion.
	type key struct{ harness, kind, owner, native string }
	amounts := map[key]float64{}
	for _, r := range samples {
		k := key{r.Harness, r.OwnerKind, r.OwnerID, r.NativeID}
		amounts[k] = max(amounts[k], r.Amount)
	}
	native, err := q.TaskReportedTranscriptCosts(ctx, string(sessionIDs))
	if err != nil {
		return nil, err
	}
	for _, r := range native {
		k := key{string(r.Harness), "session", string(r.SessionID), r.NativeRootID}
		amounts[k] = max(amounts[k], r.Amount)
	}
	transcripts, err := q.TaskReportedReviewTranscriptCosts(ctx, string(reviewIDs))
	if err != nil {
		return nil, err
	}
	for _, r := range transcripts {
		k := key{r.Harness, "review", r.ReviewID, r.NativeID}
		amounts[k] = max(amounts[k], r.Amount)
	}
	// Use each reading's shortest round-trip decimal representation. Exact
	// addition preserves sub-cent readings and is independent of map order.
	for k, value := range amounts {
		root := sessions[k.owner]
		if k.kind == "review" {
			root = reviews[k.owner]
		}
		c := costs[root]
		if excluded[k.harness] {
			if !slices.Contains(c.excluded, k.harness) {
				c.excluded = append(c.excluded, k.harness)
				slices.Sort(c.excluded)
			}
		} else {
			reading, ok := new(big.Rat).SetString(strconv.FormatFloat(value, 'f', -1, 64))
			if !ok || reading.Sign() < 0 {
				return nil, errors.New("invalid reported task cost")
			}
			if c.amount == nil {
				c.amount = reading
			} else {
				c.amount.Add(c.amount, reading)
			}
		}
		costs[root] = c
	}
	return costs, nil
}

// Budget polling and policy edits must not wait for a durable lifecycle owner.
// Bound physical-lock and database admission too, so one busy task cannot hold
// the host-wide scan. The transaction still verifies cross-process ownership.
func taskCostWrite[T any](ctx context.Context, s *Store, id domain.SessionID, fn func(context.Context, *gen.Queries) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, fn)
}

// ObserveReaderSpend commits holds with the reading, before a correction or
// downstream writer can pass admission. The scanner still owns shutdown.
func ObserveReaderSpend(ctx context.Context, q *gen.Queries, root domain.SessionID) error {
	row, err := q.GetTaskCostLimit(ctx, root)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if row.MaxCostUsd.Valid {
		cost, err := reportedTaskCost(ctx, q, root)
		if err != nil {
			return err
		}
		if _, err = q.ObserveTaskCostLimit(ctx, gen.ObserveTaskCostLimitParams{TaskID: string(root), Cost: cost}); err != nil {
			return err
		}
	}
	return observeOwnerGroup(ctx, q, "session", string(root))
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/google/uuid"
)

// All writers evaluate from the same transaction as the underlying change.
// The only external effects are dispatched later by the daemon scanner.
func observeGroup(ctx context.Context, q *gen.Queries, g gen.TaskGroup) error {
	if !g.MaxCostUsd.Valid && !g.CostHeld {
		return nil
	}
	costs, err := taskGroupCosts(ctx, q, domain.ProjectID(g.ProjectID), g.ID)
	if err != nil {
		return err
	}
	cost := costs[0]
	var usd float64
	if cost.ReportedCostUSD != nil {
		usd = *cost.ReportedCostUSD
	}
	if g.MaxCostUsd.Valid && usd >= float64(g.MaxCostUsd.Int64) {
		if g.CostHeld {
			return nil
		}
		breach := g.ID + ":" + uuid.NewString()
		if err = q.BreachGroup(ctx, gen.BreachGroupParams{ID: g.ID, BreachID: breach}); err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, m := range cost.Tasks {
			if err := q.RecordWorkQueueTaskHold(ctx, gen.RecordWorkQueueTaskHoldParams{TaskID: string(m.TaskID), OperationID: breach, Now: now}); err != nil {
				return err
			}
		}
		if err := q.ParkGroupStarts(ctx, gen.ParkGroupStartsParams{GroupID: groupColumn(g.ID), Now: nullTime(now)}); err != nil {
			return err
		}
		return q.RequestGroupStops(ctx, g.ID)
	}
	if !g.CostHeld || cost.PendingStops > 0 {
		return nil
	}
	if err = q.ReleaseGroupLimit(ctx, g.ID); err != nil {
		return err
	}
	return q.ResolveGroupNotice(ctx, gen.ResolveGroupNoticeParams{BreachID: g.BreachID, Now: sql.NullTime{Valid: true, Time: time.Now().UTC()}})
}

func observeOwnerGroup(ctx context.Context, q *gen.Queries, kind, id string) error {
	g, err := q.BudgetGroupForOwner(ctx, gen.BudgetGroupForOwnerParams{OwnerKind: kind, OwnerID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return observeGroup(ctx, q, g)
}

func (s *Store) SetTaskGroupLimit(ctx context.Context, p domain.ProjectID, ref domain.TaskGroupRef, limit *int64) error {
	if err := domain.ValidateMaxCost(limit); err != nil {
		return err
	}
	return s.groupWrite(ctx, func(q *gen.Queries) error {
		var v sql.NullInt64
		if limit != nil {
			v = sql.NullInt64{Int64: *limit, Valid: true}
		}
		n, err := q.SetGroupLimit(ctx, gen.SetGroupLimitParams{ProjectID: string(p), ID: ref.ID, Revision: ref.Revision, MaxCostUsd: v})
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrTaskGroupConflict
		}
		g, err := q.GetTaskGroup(ctx, gen.GetTaskGroupParams{ProjectID: string(p), ID: ref.ID})
		if err != nil {
			return err
		}
		return observeGroup(ctx, q, g)
	})
}

// ResumeTaskGroup removes only the interruption fence. It never launches a
// controller, replays input, or changes a queue or an individual task policy.
func (s *Store) ResumeTaskGroup(ctx context.Context, p domain.ProjectID, ref domain.TaskGroupRef) error {
	return s.groupWrite(ctx, func(q *gen.Queries) error {
		n, err := q.ResumeGroup(ctx, gen.ResumeGroupParams{ProjectID: string(p), ID: ref.ID, Revision: ref.Revision})
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrTaskGroupConflict
		}
		if err = q.ClearGroupStops(ctx, ref.ID); err != nil {
			return err
		}
		g, err := q.GetTaskGroup(ctx, gen.GetTaskGroupParams{ProjectID: string(p), ID: ref.ID})
		if err != nil {
			return err
		}
		return observeGroup(ctx, q, g)
	})
}

func requireGroupOpen(ctx context.Context, q *gen.Queries, id string) error {
	if id == "" {
		return nil
	}
	blocked, err := q.GroupBlocked(ctx, id)
	if err != nil {
		return err
	}
	if blocked {
		return domain.ErrTaskGroupBudget
	}
	return nil
}

// Check before draining any history and again in the deletion transaction.
// A helper's reports are part of its parent task's protected history.
func protectGroupHistory(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	g, err := q.GroupForTask(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if g.CostHeld || g.ResumeRequired {
		return domain.ErrTaskGroupBudget
	}
	if !g.MaxCostUsd.Valid {
		return nil
	}
	row, err := q.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if row.TaskParentID.Valid {
		id = domain.SessionID(row.TaskParentID.String)
	}
	costs, err := reportedTaskCosts(ctx, q, []domain.SessionID{id})
	if err != nil {
		return err
	}
	c := costs[id]
	if c.amount != nil && c.amount.Sign() > 0 || len(c.excluded) > 0 {
		return domain.ErrTaskGroupBudget
	}
	return nil
}

func (s *Store) QueueBudgetBlocked(ctx context.Context, id string) (bool, error) {
	return s.qr.QueueBudgetBlocked(ctx, id)
}

// Polling also recovers persisted shutdown requests independently of usage
// availability. A failed read can never confirm or release an existing hold.
func (s *Store) reconcileGroupLimits(ctx context.Context) ([]domain.TaskCostLimit, error) {
	groups, err := s.qr.ListBudgetGroups(ctx)
	var failures []error
	if err != nil {
		failures = append(failures, err)
	}
	for _, g := range groups {
		err = s.groupWrite(ctx, func(q *gen.Queries) error {
			current, err := q.GetTaskGroup(ctx, gen.GetTaskGroupParams{ProjectID: g.ProjectID, ID: g.ID})
			if err != nil {
				return err
			}
			return observeGroup(ctx, q, current)
		})
		if err != nil {
			failures = append(failures, fmt.Errorf("group %s budget: %w", g.ID, err))
		}
	}
	stops, err := s.qr.ListGroupStops(ctx)
	out := make([]domain.TaskCostLimit, 0, len(stops))
	for _, r := range stops {
		out = append(out, domain.TaskCostLimit{TaskID: domain.SessionID(r.TaskID), GroupStopID: r.BreachID})
	}
	return out, errors.Join(append(failures, err)...)
}

func (s *Store) GroupCostNotices(ctx context.Context) ([]ports.NotificationIntent, error) {
	rows, err := s.qr.ListGroupNotices(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ports.NotificationIntent, 0, len(rows))
	for _, g := range rows {
		out = append(out, ports.NotificationIntent{Type: domain.NotificationNeedsInput, ProjectID: domain.ProjectID(g.ProjectID), SessionDisplayName: g.Name, SourceKey: "group-cost:" + g.BreachID, FailureReason: "Member teams are stopping. Open Group spend on the project board, raise or remove the shared limit, then allow resumption after shutdown."})
	}
	return out, nil
}

package store

import (
	"context"
	"database/sql"
	"math/big"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// TaskGroupCosts reads the catalog, membership, settings and usage from one
// snapshot. A group ID narrows the read and includes that group's history.
func (s *Store) TaskGroupCosts(ctx context.Context, p domain.ProjectID, groupID string) ([]domain.TaskGroupCost, error) {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := taskGroupCosts(ctx, s.qr.WithTx(tx), p, groupID)
	if err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

func taskGroupCosts(ctx context.Context, q *gen.Queries, p domain.ProjectID, groupID string) ([]domain.TaskGroupCost, error) {
	return groupCostsIncluding(ctx, q, p, groupID, "")
}

func (s *Store) PreviewTaskGroup(ctx context.Context, p domain.ProjectID, groupID string, id domain.SessionID) (domain.TaskGroupPreview, error) {
	var result domain.TaskGroupPreview
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	q := s.qr.WithTx(tx)
	r, err := q.GetSession(ctx, id)
	if err != nil {
		return result, err
	}
	if projectIDValue(r.ProjectID) != p || r.Kind != domain.KindWorker || r.TaskParentID.Valid || r.IsTaskPreparation {
		return result, domain.ErrTaskGroupConflict
	}
	costs, err := groupCostsIncluding(ctx, q, p, groupID, id)
	if err != nil {
		return result, err
	}
	cost := costs[0]
	for _, task := range cost.Tasks {
		if task.TaskID == id && task.ReportedCostUSD != nil {
			result.TaskUSD = *task.ReportedCostUSD
		}
	}
	if cost.ReportedCostUSD != nil {
		result.ProjectedUSD = *cost.ReportedCostUSD
	}
	result.WouldHold = cost.Reached || cost.ResumeRequired || cost.MaxCostUSD != nil && result.ProjectedUSD >= float64(*cost.MaxCostUSD)
	return result, tx.Commit()
}

func groupCostsIncluding(ctx context.Context, q *gen.Queries, p domain.ProjectID, groupID string, candidate domain.SessionID) ([]domain.TaskGroupCost, error) {
	groups, err := q.ListTaskGroups(ctx, string(p))
	if err != nil {
		return nil, err
	}
	// A group already proves its project exists via the foreign key. Only
	// an empty catalog needs a separate check for a missing project.
	if len(groups) == 0 {
		if _, err := q.GetProject(ctx, p); err != nil {
			return nil, err
		}
	}
	out := make([]domain.TaskGroupCost, 0, len(groups))
	index := map[string]int{}
	for _, g := range groups {
		if groupID != "" && g.ID != groupID {
			continue
		}
		index[g.ID] = len(out)
		cost := domain.TaskGroupCost{GroupID: g.ID, Revision: g.Revision, Reached: g.CostHeld, ResumeRequired: g.ResumeRequired}
		if g.MaxCostUsd.Valid {
			cost.MaxCostUSD = &g.MaxCostUsd.Int64
		}
		out = append(out, cost)
	}
	if groupID != "" && len(out) == 0 {
		return nil, sql.ErrNoRows
	}
	members, err := q.TaskGroupCostRoots(ctx, gen.TaskGroupCostRootsParams{ProjectID: string(p), GroupID: groupID})
	if err != nil {
		return nil, err
	}
	if candidate != "" {
		for _, m := range members {
			if m.TaskID == candidate {
				candidate = ""
				break
			}
		}
		if candidate != "" {
			members = append(members, gen.TaskGroupCostRootsRow{GroupID: groupID, TaskID: candidate})
		}
	}
	ids := make([]domain.SessionID, len(members))
	for i, m := range members {
		ids[i] = m.TaskID
	}
	costs, err := reportedTaskCosts(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	totals := make([]big.Rat, len(out))
	for _, m := range members {
		i := index[m.GroupID]
		g := &out[i]
		g.TaskCount++
		g.PendingStops += int(m.Pending)
		c := costs[m.TaskID]
		if c.amount != nil {
			g.ReportingTaskCount++
			totals[i].Add(&totals[i], c.amount)
		}
		if groupID != "" {
			member := domain.TaskGroupCostMember{TaskID: m.TaskID, DisplayName: strings.TrimSpace(m.DisplayName), Archived: m.IsTerminated, ExcludedHarnesses: c.excluded}
			if member.DisplayName == "" {
				member.DisplayName = string(m.TaskID)
			}
			if c.amount != nil {
				usd, err := reportedUSD(c.amount)
				if err != nil {
					return nil, err
				}
				member.ReportedCostUSD = &usd
			}
			g.Tasks = append(g.Tasks, member)
		}
	}
	history, err := q.GroupBudgetCharges(ctx, gen.GroupBudgetChargesParams{ProjectID: string(p), GroupID: groupID})
	if err != nil {
		return nil, err
	}
	hasHistory := make([]bool, len(out))
	for _, charge := range history {
		amount, err := costReading(charge.Amount)
		if err != nil {
			return nil, err
		}
		i := index[charge.GroupID]
		hasHistory[i] = true
		totals[i].Add(&totals[i], amount)
	}
	for i, g := range out {
		if g.TaskCount > 0 && g.ReportingTaskCount == 0 && !hasHistory[i] {
			continue
		}
		usd, err := reportedUSD(&totals[i])
		if err != nil {
			return nil, err
		}
		out[i].ReportedCostUSD = &usd
	}
	return out, nil
}

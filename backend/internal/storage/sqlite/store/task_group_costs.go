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
	if _, err := q.GetProject(ctx, p); err != nil {
		return nil, err
	}
	groups, err := q.ListTaskGroups(ctx, string(p))
	if err != nil {
		return nil, err
	}
	out := make([]domain.TaskGroupCost, 0, len(groups))
	index := map[string]int{}
	for _, g := range groups {
		if groupID != "" && g.ID != groupID {
			continue
		}
		index[g.ID] = len(out)
		out = append(out, domain.TaskGroupCost{GroupID: g.ID})
	}
	if groupID != "" && len(out) == 0 {
		return nil, sql.ErrNoRows
	}
	members, err := q.TaskGroupCostRoots(ctx, gen.TaskGroupCostRootsParams{ProjectID: string(p), GroupID: groupID})
	if err != nil {
		return nil, err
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
	for i, g := range out {
		if g.TaskCount > 0 && g.ReportingTaskCount == 0 {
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

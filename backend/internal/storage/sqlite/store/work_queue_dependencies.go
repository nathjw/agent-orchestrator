package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// replaceWorkQueueDependencies runs inside the brief mutation transaction. The
// write lock serializes graph edits with admission, including opposing edges.
func replaceWorkQueueDependencies(ctx context.Context, q *gen.Queries, item domain.WorkQueueItem) error {
	if len(item.DependencyIDs) > 1000 {
		return fmt.Errorf("%w: choose at most 1,000 dependencies", domain.ErrWorkQueueDependency)
	}
	seen := make(map[string]bool, len(item.DependencyIDs))
	for _, id := range item.DependencyIDs {
		if id == item.ID || seen[id] {
			return fmt.Errorf("%w: dependencies must be distinct and cannot include this item", domain.ErrWorkQueueDependency)
		}
		seen[id] = true
		dependency, err := q.GetWorkQueueItem(ctx, id)
		if errors.Is(err, sql.ErrNoRows) || err == nil && dependency.ProjectID != string(item.ProjectID) {
			return fmt.Errorf("%w: dependency %q must exist in this project", domain.ErrWorkQueueDependency, id)
		}
		if err != nil {
			return err
		}
		cycle, err := q.WorkQueueDependencyReaches(ctx, gen.WorkQueueDependencyReachesParams{DependencyID: id, ItemID: item.ID})
		if err != nil {
			return err
		}
		if cycle {
			return fmt.Errorf("%w: dependency %q would create a cycle", domain.ErrWorkQueueDependency, id)
		}
	}
	if err := q.ClearWorkQueueDependencies(ctx, item.ID); err != nil {
		return err
	}
	for _, id := range item.DependencyIDs {
		if err := q.InsertWorkQueueDependency(ctx, gen.InsertWorkQueueDependencyParams{ItemID: item.ID, DependencyID: id}); err != nil {
			return err
		}
	}
	return nil
}

func loadWorkQueueItemRelations(ctx context.Context, q *gen.Queries, item *domain.WorkQueueItem) error {
	items := []domain.WorkQueueItem{*item}
	if err := loadWorkQueueRelations(ctx, q, items); err != nil {
		return err
	}
	*item = items[0]
	return nil
}

// loadWorkQueueRelations uses one indexed batch query, including references to
// completed history outside the bounded queue page.
func loadWorkQueueRelations(ctx context.Context, q *gen.Queries, items []domain.WorkQueueItem) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	byID := make(map[string]*domain.WorkQueueItem, len(items))
	for n := range items {
		item := &items[n]
		item.DependencyIDs = nil
		item.Dependencies = nil
		item.Dependents = nil
		ids = append(ids, item.ID)
		byID[item.ID] = item
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := q.ListWorkQueueRelations(ctx, string(data))
	if err != nil {
		return err
	}
	for _, row := range rows {
		item := byID[row.OwnerID]
		ref := domain.WorkQueueDependency{ID: row.ID, Title: row.Title, LaneID: row.LaneID, State: row.State, Outcome: row.Outcome, Draft: row.Draft}
		if row.Direction == "dependency" {
			item.DependencyIDs = append(item.DependencyIDs, row.ID)
			item.Dependencies = append(item.Dependencies, ref)
		} else {
			item.Dependents = append(item.Dependents, ref)
		}
	}
	return nil
}

// deletePendingWorkQueueItem keeps the atomic SQL guard and classifies a refused
// deletion in the same transaction. Scope, state and revision conflicts take
// precedence over dependency restrictions; agent callers authorize before this.
func deletePendingWorkQueueItem(ctx context.Context, q *gen.Queries, params gen.DeletePendingWorkQueueItemParams) error {
	n, err := q.DeletePendingWorkQueueItem(ctx, params)
	if err != nil || n != 0 {
		return queueChanged(n, err)
	}
	referenced, err := q.WorkQueueDeletionBlockedByDependents(ctx, gen.WorkQueueDeletionBlockedByDependentsParams(params))
	if err != nil {
		return err
	}
	if referenced {
		return domain.ErrWorkQueueItemRequired
	}
	return domain.ErrWorkQueueConflict
}

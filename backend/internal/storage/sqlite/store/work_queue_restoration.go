package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

type workQueueRestorationKey struct{}
type workQueueRestoration struct {
	item     string
	revision int64
}

// WorkQueueRestorationContext binds subsequent effects to the item snapshot
// used to choose controllers and inputs. A hold advances this revision before
// stopping, and release never restores it. Keep this context through admission;
// do not refresh the token after a conflict or retain it for background work.
func (s *Store) WorkQueueRestorationContext(ctx context.Context, item domain.WorkQueueItem) (context.Context, error) {
	ctx = context.WithValue(ctx, workQueueRestorationKey{}, workQueueRestoration{item: item.ID, revision: item.Revision})
	return ctx, s.ValidateWorkQueueRestoration(ctx)
}

// ValidateWorkQueueRestoration rejects stale restoration before external I/O.
// Storage writers also run the same check inside their mutation transaction.
func (s *Store) ValidateWorkQueueRestoration(ctx context.Context) error {
	return verifyWorkQueueRestoration(ctx, s.qr)
}

func verifyWorkQueueRestoration(ctx context.Context, q *gen.Queries) error {
	expected, ok := ctx.Value(workQueueRestorationKey{}).(workQueueRestoration)
	if !ok {
		return nil
	}
	item, err := q.GetWorkQueueItem(ctx, expected.item)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrWorkQueueConflict
	}
	if err != nil {
		return err
	}
	if item.ObsoleteAgents || item.Revision != expected.revision {
		return domain.ErrWorkQueueConflict
	}
	return nil
}

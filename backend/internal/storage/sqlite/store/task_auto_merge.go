package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func autoMergeFromRow(r gen.TaskAutoMerge) domain.TaskAutoMerge {
	return domain.TaskAutoMerge{TaskID: domain.SessionID(r.TaskID), Enabled: r.Enabled, Revision: r.Revision, Owner: "task", State: r.State, Reason: r.Reason}
}

// TaskAutoMerge resolves the single effective policy, including retained queue
// follow-up ownership. A task setting can never override queue cancellation.
func (s *Store) TaskAutoMerge(ctx context.Context, id domain.SessionID) (domain.TaskAutoMerge, error) {
	rec, found, err := s.GetSession(ctx, id)
	if err != nil {
		return domain.TaskAutoMerge{}, err
	}
	if !found {
		return domain.TaskAutoMerge{}, sql.ErrNoRows
	}
	if rec.TaskParentID != "" {
		id = rec.TaskParentID
	}
	if i, found, err := s.WorkQueueItemForSession(ctx, id); err != nil {
		return domain.TaskAutoMerge{}, err
	} else if found {
		reason := i.Error
		if reason == "" {
			reason = "Managed by the work queue: " + i.Phase
		}
		state := "pending"
		if !i.Settings.AutoMerge {
			state = "off"
		} else if i.Outcome == "completed" {
			state = "merged"
		} else if i.Outcome == "cancelled" || i.CancelRequested || i.Phase == "blocked" || i.Phase == "paused" || i.Phase == "stopping" {
			state = "blocked"
		}
		return domain.TaskAutoMerge{TaskID: id, Enabled: i.Settings.AutoMerge, Revision: i.Revision, Owner: "queue", State: state, Reason: reason}, nil
	}
	row, err := s.qr.GetTaskAutoMerge(ctx, string(id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TaskAutoMerge{TaskID: id, Owner: "task", State: "off", Reason: "Daemon Auto Merge is off"}, nil
	}
	return autoMergeFromRow(row), err
}

// SetTaskAutoMerge updates root-task opt-in after checking queue ownership and revision.
func (s *Store) SetTaskAutoMerge(ctx context.Context, id domain.SessionID, enabled bool, revision int64) (domain.TaskAutoMerge, error) {
	// A single interactive edit can wait through short writer contention.
	// Keep the caller deadline and reject durable operation ownership in
	// the transaction, without borrowing the background budget scan slice.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (domain.TaskAutoMerge, error) {
		rec, err := q.GetSession(ctx, id)
		if err != nil {
			return domain.TaskAutoMerge{}, err
		}
		if enabled {
			typ := domain.TaskType(rec.TaskType)
			if err := typ.Require(typ.Eligibility().AutoMerge); err != nil {
				return domain.TaskAutoMerge{}, err
			}
		}
		if rec.TaskParentID.Valid || rec.Kind != domain.KindWorker {
			return domain.TaskAutoMerge{}, errors.New("edit the root task's Auto Merge setting")
		}
		if _, err = q.FindWorkQueueItemForSession(ctx, id); err == nil {
			return domain.TaskAutoMerge{}, domain.ErrWorkQueueConflict
		} else if !errors.Is(err, sql.ErrNoRows) {
			return domain.TaskAutoMerge{}, err
		}
		row, err := q.GetTaskAutoMerge(ctx, string(id))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return domain.TaskAutoMerge{}, err
		}
		if row.Revision != revision {
			return domain.TaskAutoMerge{}, domain.ErrWorkQueueConflict
		}
		state, reason := "off", "Daemon Auto Merge is off"
		if enabled {
			state, reason = "pending", "Waiting for tracked PRs and merge guards"
		}
		if err := q.SetTaskAutoMerge(ctx, gen.SetTaskAutoMergeParams{TaskID: string(id), Enabled: enabled, State: state, Reason: reason}); err != nil {
			return domain.TaskAutoMerge{}, err
		}
		row, err = q.GetTaskAutoMerge(ctx, string(id))
		return autoMergeFromRow(row), err
	})
}

// ListTaskAutoMerge returns enabled direct-task policies for reconciliation.
func (s *Store) ListTaskAutoMerge(ctx context.Context) ([]domain.TaskAutoMerge, error) {
	rows, err := s.qr.ListTaskAutoMerge(ctx)
	out := make([]domain.TaskAutoMerge, 0, len(rows))
	for _, r := range rows {
		out = append(out, autoMergeFromRow(r))
	}
	return out, err
}

// ObserveTaskAutoMerge saves bounded status text only for the observed policy revision.
func (s *Store) ObserveTaskAutoMerge(ctx context.Context, p domain.TaskAutoMerge, state, reason string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.ObserveTaskAutoMerge(ctx, gen.ObserveTaskAutoMergeParams{TaskID: string(p.TaskID), Revision: p.Revision, State: state, Reason: domain.BoundCoordinationText(reason, 1000)})
}

// ListTaskAutoMergeWork returns coordination work relevant to the task's merge barriers.
func (s *Store) ListTaskAutoMergeWork(ctx context.Context, id domain.SessionID) ([]domain.CoordinationWork, error) {
	rows, err := s.qr.ListTaskAutoMergeWork(ctx, id)
	return coordinationRows(rows), err
}

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// WorkQueueItemForRequest includes startup receipts and work in child tabs.
func (s *Store) WorkQueueItemForRequest(ctx context.Context, id string) (domain.WorkQueueItem, bool, error) {
	r, err := s.qr.FindWorkQueueItemForRequest(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.WorkQueueItem{}, false, nil
	}
	if err != nil {
		return domain.WorkQueueItem{}, false, err
	}
	out, err := itemFromGen(r)
	return out, err == nil, err
}

// ListWorkQueueOwnedRequests includes joins targeted at the lead by its caller.
func (s *Store) ListWorkQueueOwnedRequests(ctx context.Context, item string) ([]domain.CoordinationWork, error) {
	r, err := s.qr.ListWorkQueueOwnedRequests(ctx, item)
	return coordinationRows(r), err
}

// ListFailedWorkQueueInputs finds terminal inputs without completion callbacks.
// Retired failures have a wake diagnostic and must not re-block human recovery.
func (s *Store) ListFailedWorkQueueInputs(ctx context.Context, item string) ([]domain.CoordinationWork, error) {
	r, err := s.qr.ListFailedWorkQueueInputs(ctx, item)
	return coordinationRows(r), err
}

// UncertainWorkQueueInput retains uncertainty even after callback retirement.
func (s *Store) UncertainWorkQueueInput(ctx context.Context, item string) (string, error) {
	id, err := s.qr.UncertainWorkQueueInput(ctx, item)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// WorkQueueContinuation reads an immutable replacement link.
func (s *Store) WorkQueueContinuation(ctx context.Context, id string) (string, bool, error) {
	r, err := s.qr.GetWorkQueueContinuation(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return r, err == nil, err
}

// ReserveWorkQueueContinuation atomically saves its link and suppressed callback.
func (s *Store) ReserveWorkQueueContinuation(ctx context.Context, original, item string, generation int64, w domain.CoordinationWork) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	id := w.ID
	err := s.inTx(ctx, "continue paused queue work", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		old, err := q.GetWorkQueueContinuation(ctx, original)
		if err == nil {
			id = old
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		prior, err := q.GetCoordinationWork(ctx, original)
		if err != nil {
			return err
		}
		if prior.Phase == "finished" {
			return domain.ErrWorkQueueConflict
		}
		if err := q.InsertCoordinationWork(ctx, gen.InsertCoordinationWorkParams{ID: w.ID, RequestHash: w.RequestHash, CallerSessionID: string(w.CallerSessionID), TargetSessionID: string(w.TargetSessionID), MessageMetadataJson: w.MessageMetadata.JSON(), Operation: w.Operation, PayloadJson: w.PayloadJSON, CreatedAt: w.CreatedAt, UpdatedAt: w.CreatedAt}); err != nil {
			return err
		}
		if err := q.SuppressWorkQueueCallback(ctx, w.ID); err != nil {
			return err
		}
		return q.InsertWorkQueueContinuation(ctx, gen.InsertWorkQueueContinuationParams{OriginalRequestID: original, ReplacementRequestID: w.ID, ItemID: item, Generation: generation, CreatedAt: w.CreatedAt})
	})
	return id, err
}

// ForwardWorkQueueContinuation carries the replacement's exact turn into its original receipt.
func (s *Store) ForwardWorkQueueContinuation(ctx context.Context, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "forward resumed request", func(q *gen.Queries) error {
		replacement, err := q.GetWorkQueueContinuation(ctx, id)
		if err != nil {
			return err
		}
		r, err := q.GetCoordinationWork(ctx, replacement)
		if err != nil || r.Phase != "finished" {
			return err
		}
		_, err = q.ForwardWorkQueueContinuation(ctx, gen.ForwardWorkQueueContinuationParams{OriginalID: id, Outcome: r.Outcome, ResultExcerpt: r.ResultExcerpt, ErrorMessage: r.ErrorMessage, TargetTurnID: r.TargetTurnID, TargetLaunchID: r.TargetLaunchID, TargetNativeID: r.TargetNativeID, TargetProviderTurnID: r.TargetProviderTurnID, TargetMode: r.TargetMode, AcceptedAt: r.AcceptedAt, CompletedAt: r.CompletedAt, UpdatedAt: r.UpdatedAt})
		return err
	})
}

func queueRequestHeld(ctx context.Context, q *gen.Queries, id string) (bool, error) {
	item, err := q.FindWorkQueueItemForRequest(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	queue, err := q.GetProjectWorkQueue(ctx, item.ProjectID)
	if err != nil {
		return false, err
	}
	if !queue.Running || item.CancelRequested || item.Phase == "paused" || item.Phase == "stopping" || strings.HasPrefix(item.Error, "Manual intervention required: ") {
		return true, nil
	}
	if item.State == "completed" {
		_, err := q.GetWorkQueuePause(ctx, item.ID)
		if err == nil {
			return true, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	return false, nil
}

// CancelWorkQueueRequests consumes pending outcomes only after confirmed process shutdown.
func (s *Store) CancelWorkQueueRequests(ctx context.Context, item string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "cancel queue receipts", func(q *gen.Queries) error {
		rows, err := q.ListWorkQueueOwnedRequests(ctx, item)
		if err != nil {
			return err
		}
		for _, w := range rows {
			if _, err = q.FinishCoordinationWork(ctx, coordinationFinishParams(w.ID, "cancelled", "", "Work item cancelled", now)); err != nil {
				return err
			}
			if err := q.SuppressWorkQueueCallback(ctx, w.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SaveWorkQueuePause preserves the first pre-stop snapshot for one intent generation.
func (s *Store) SaveWorkQueuePause(ctx context.Context, item string, generation int64, p domain.WorkQueuePause) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.SaveWorkQueuePause(ctx, gen.SaveWorkQueuePauseParams{ItemID: item, Generation: generation, SnapshotJson: string(data)})
}

// GetWorkQueuePause reads the last confirmed stop's retained controllers.
func (s *Store) GetWorkQueuePause(ctx context.Context, item string) (domain.WorkQueuePause, bool, error) {
	var out domain.WorkQueuePause
	data, err := s.qr.GetWorkQueuePause(ctx, item)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	err = json.Unmarshal([]byte(data), &out)
	return out, err == nil, err
}

// AdvanceWorkQueueEpoch fences recovery inputs while preserving scheduling intent.
func (s *Store) AdvanceWorkQueueEpoch(ctx context.Context, project domain.ProjectID, now time.Time) (domain.ProjectWorkQueue, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	row, err := s.qw.AdvanceWorkQueueEpoch(ctx, gen.AdvanceWorkQueueEpochParams{ProjectID: string(project), UpdatedAt: now})
	return workQueueFromGen(row), err
}

// ClearWorkQueuePause consumes a snapshot only after restoration has succeeded.
func (s *Store) ClearWorkQueuePause(ctx context.Context, item string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "clear queue pause", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		return q.ClearWorkQueuePause(ctx, item)
	})
}

// MarkWorkQueuePauseStopped records confirmed shutdown, without replacing owners.
func (s *Store) MarkWorkQueuePauseStopped(ctx context.Context, item string, generation int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.qw.MarkWorkQueuePauseStopped(ctx, gen.MarkWorkQueuePauseStoppedParams{ItemID: item, Generation: generation})
	return err
}

// MarkWorkQueuePauseResuming invalidates shutdown before any owner can restart.
// A stale/missing snapshot cannot authorize restoration, and retries do not
// rewrite an already-invalidated snapshot or emit duplicate change events.
func (s *Store) MarkWorkQueuePauseResuming(ctx context.Context, item string, generation int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "admit queue restoration", func(q *gen.Queries) error {
		if err := verifyWorkQueueRestoration(ctx, q); err != nil {
			return err
		}
		n, err := q.MarkWorkQueuePauseResuming(ctx, gen.MarkWorkQueuePauseResumingParams{ItemID: item, Generation: generation})
		return queueChanged(n, err)
	})
}

// CompleteWorkQueueFollowupCancellation retains confirmed cancellation rather
// than falsifying unsettled checkpoint facts or losing completion on restart.
func (s *Store) CompleteWorkQueueFollowupCancellation(ctx context.Context, item domain.WorkQueueItem, generation int64, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "complete follow-up cancellation", func(q *gen.Queries) error {
		n, err := q.CompleteWorkQueueFollowupCancellation(ctx, gen.CompleteWorkQueueFollowupCancellationParams{ItemID: item.ID, Generation: generation, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID)})
		if err := queueChanged(n, err); err != nil {
			return err
		}
		message := item.Error
		if strings.HasPrefix(message, "Follow-up ") {
			message = ""
		}
		if message != item.Error || item.RuntimeFailures != 0 {
			n, err = q.SetWorkQueueFollowupError(ctx, gen.SetWorkQueueFollowupErrorParams{ID: item.ID, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID), Error: message, RuntimeFailures: 0, Now: now})
			return queueChanged(n, err)
		}
		return nil
	})
}

// InvalidateWorkQueueFollowupCancellation fences a later live owned controller
// before shutdown is retried. Checkpoint-only residue and foreign/stale proofs
// cannot invalidate confirmed cancellation or create duplicate change events.
func (s *Store) InvalidateWorkQueueFollowupCancellation(ctx context.Context, item domain.WorkQueueItem, generation int64) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.InvalidateWorkQueueFollowupCancellation(ctx, gen.InvalidateWorkQueueFollowupCancellationParams{ItemID: item.ID, Generation: generation, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID)})
	return n > 0, err
}

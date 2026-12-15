package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// ListStoppedTaskReviewers finds legacy handle clears covered by a successful
// task stop. The caller must separately verify runtime absence.
func (s *Store) ListStoppedTaskReviewers(ctx context.Context) ([]domain.Review, error) {
	rows, err := s.qr.ListStoppedTaskReviewers(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]domain.Review, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewFromReview(gen.GetReviewByIDRow(row)))
	}
	return out, nil
}

// SettleReviewerStop releases only the captured owners. Keep the work check,
// Chat cleanup, activity transition and run acknowledgements in one transaction.
// A late hook may have saved a native ID during shutdown. Never overwrite it
// with a snapshot taken before shutdown.
func (s *Store) SettleReviewerStop(ctx context.Context, id domain.SessionID, stop domain.ReviewerStop, now time.Time) error {
	_, err := taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error {
		return verifyTaskMutation(ctx, q, id)
	}, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		for _, review := range stop.Reviews {
			if review.SessionID != id {
				return struct{}{}, domain.ErrTaskChanged
			}
			if err := releaseReviewer(ctx, q, review, stop, now); err != nil {
				return struct{}{}, err
			}
		}
		for _, run := range stop.CancelRuns {
			if run.SessionID != id || stop.IdleOnly || stop.RecoverTaskStop {
				return struct{}{}, domain.ErrTaskChanged
			}
			if err := q.CancelStoppedReviewRun(ctx, gen.CancelStoppedReviewRunParams{ID: run.ID, ReviewID: run.ReviewID, Body: stop.Reason}); err != nil {
				return struct{}{}, err
			}
		}
		return struct{}{}, nil
	})
	return err
}

func releaseReviewer(ctx context.Context, q *gen.Queries, expected domain.Review, stop domain.ReviewerStop, now time.Time) error {
	r, err := q.GetReviewByID(ctx, expected.ID)
	if err != nil {
		return err
	}
	if !reviewFromReview(r).SameRuntime(expected) {
		return domain.ErrTaskChanged
	}
	if stop.RecoverTaskStop {
		rows, err := q.ListStoppedTaskReviewers(ctx, r.ID)
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return domain.ErrTaskChanged
		}
	}
	idleOnly := stop.IdleOnly || stop.RecoverTaskStop
	if idleOnly {
		pending, err := q.ReviewChatRetirementHasWork(ctx, r.ID)
		if err != nil {
			return err
		}
		if pending {
			return domain.ErrTaskChanged
		}
	}
	if expected.InterfaceMode == domain.ReviewerInterfaceChat && !expected.RuntimeReleased() {
		conversation, err := q.SelectConversationByReview(ctx, nullableString(r.ID))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if idleOnly {
				pending, err := q.HasPendingConversationInteractions(ctx, conversation.ID)
				if err != nil {
					return err
				}
				if pending {
					return domain.ErrTaskChanged
				}
			}
			if _, err := cleanupOwnedReviewControllerWork(ctx, q, r.ID, conversation.ID, r.ControllerGeneration, now, false, false); err != nil {
				return err
			}
		}
	}
	return q.ReleaseReviewer(ctx, gen.ReleaseReviewerParams{ID: r.ID, Archive: stop.Archive || r.IsArchived, UpdatedAt: now})
}

// RecordFailedReviewerLaunch retains the actual handle for retry when cleanup
// fails. Otherwise release and roll back under the same ownership check so a
// later launch cannot be overwritten between those two writes.
func (s *Store) RecordFailedReviewerLaunch(ctx context.Context, id domain.SessionID, failed domain.ReviewerLaunchFailure, now time.Time) error {
	_, err := taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error {
		return verifyTaskMutation(ctx, q, id)
	}, func(ctx context.Context, q *gen.Queries) (bool, error) {
		row, err := q.GetReviewByID(ctx, failed.ReviewID)
		if err != nil {
			return false, err
		}
		r := reviewFromReview(row)
		if r.SessionID != id || r.IsArchived || failed.LaunchID == "" || r.ReviewerLaunchID != failed.LaunchID ||
			r.InterfaceMode != failed.InterfaceMode || r.ControllerGeneration != failed.ControllerGeneration || failed.HandleID == "" ||
			(r.InterfaceMode == domain.ReviewerInterfaceChat && failed.ControllerGeneration == "") {
			return false, domain.ErrTaskChanged
		}
		if !failed.StopConfirmed {
			r.ReviewerHandleID = failed.HandleID
			r.ReviewerActivityState = domain.ActivityActive
			return restoreReviewLaunchState(ctx, q, r, now)
		}
		if err := releaseReviewer(ctx, q, r, domain.ReviewerStop{}, now); err != nil {
			return false, err
		}
		if prior := failed.Restore; prior != nil {
			if prior.SessionID != id || prior.ID != r.ID {
				return false, domain.ErrTaskChanged
			}
			return restoreReviewLaunchState(ctx, q, *prior, now)
		}
		return true, nil
	})
	return err
}

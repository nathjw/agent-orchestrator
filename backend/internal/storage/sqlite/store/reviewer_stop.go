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

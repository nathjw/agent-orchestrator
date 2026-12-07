package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// ListOpenReviewTargets returns passive subjects, never implementation claims.
func (s *Store) ListOpenReviewTargets(ctx context.Context) ([]domain.ReviewTarget, error) {
	rows, err := s.qr.ListOpenReviewTargets(ctx)
	if err != nil {
		return nil, err
	}
	targets := make([]domain.ReviewTarget, 0, len(rows))
	for _, row := range rows {
		target, err := decodeReviewTarget(row)
		if err != nil {
			return nil, err
		}
		targets = append(targets, target)
	}
	return targets, nil
}

// ObserveReviewTarget updates only the open task's target snapshot. A stale poll
// cannot reopen history, alter a review request or take implementation ownership.
func (s *Store) ObserveReviewTarget(ctx context.Context, target domain.ReviewTarget) error {
	scoped, release, err := s.TryAcquireTaskMutation(ctx, target.TaskID)
	if err != nil {
		return err
	}
	defer release()
	return s.taskWrite(scoped, target.TaskID, func(ctx context.Context, q *gen.Queries) error {
		task, err := q.GetTaskWorkflow(ctx, target.TaskID)
		if err != nil {
			return err
		}
		if task.Lifecycle != string(domain.TaskOpen) {
			return domain.ErrTaskExecutionClosed
		}
		old, found, err := reviewTarget(ctx, q, target.TaskID)
		if err != nil {
			return err
		}
		if !found || old.PR.URL != target.PR.URL {
			return domain.ErrTaskChanged
		}
		// Confirmed merge evidence is terminal even if an older request returns late.
		if old.PR.Merged || target.UpdatedAt.Before(old.UpdatedAt) || (old.LastAttemptAt != nil && target.UpdatedAt.Before(*old.LastAttemptAt)) {
			return nil
		}
		target.PR.SessionID = ""
		snapshot, err := json.Marshal(reviewTargetSnapshot{PullRequest: target.PR, LastAttemptAt: &target.UpdatedAt})
		if err != nil {
			return err
		}
		return q.UpdateReviewTargetSnapshot(ctx, gen.UpdateReviewTargetSnapshotParams{TaskID: string(target.TaskID), SnapshotJson: string(snapshot), UpdatedAt: target.UpdatedAt})
	})
}

// RecordReviewObservationUnavailable retains confirmed facts and marks only the
// failed refresh. This cannot archive, reopen, claim or request another review.
func (s *Store) RecordReviewObservationUnavailable(ctx context.Context, id domain.SessionID, at time.Time) error {
	scoped, release, err := s.TryAcquireTaskMutation(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	return s.taskWrite(scoped, id, func(ctx context.Context, q *gen.Queries) error {
		task, err := q.GetTaskWorkflow(ctx, id)
		if err != nil {
			return err
		}
		if task.Lifecycle != string(domain.TaskOpen) {
			return domain.ErrTaskExecutionClosed
		}
		target, found, err := reviewTarget(ctx, q, id)
		if err != nil {
			return err
		}
		if !found || target.PR.Merged || at.Before(target.UpdatedAt) || (target.LastAttemptAt != nil && at.Before(*target.LastAttemptAt)) {
			return nil
		}
		snapshot, err := json.Marshal(reviewTargetSnapshot{PullRequest: target.PR, ObservationUnavailable: true, LastAttemptAt: &at})
		if err != nil {
			return err
		}
		return q.UpdateReviewTargetSnapshot(ctx, gen.UpdateReviewTargetSnapshotParams{TaskID: string(id), SnapshotJson: string(snapshot), UpdatedAt: target.UpdatedAt})
	})
}

// validateReviewArchive runs at both durable admission and final commit.
func validateReviewArchive(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	rec, err := q.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if rec.TaskType != string(domain.TaskPRReview) || rec.TaskParentID.Valid {
		return domain.ErrTaskTypeIneligible
	}
	task, err := q.GetTaskWorkflow(ctx, id)
	if err != nil {
		return err
	}
	if !task.ReviewAutoArchiveOnMerge {
		return domain.ErrTaskDeliveryUnaccepted
	}
	if err := requireReviewRequestExecution(ctx, q, id); err != nil {
		return err
	}
	budget, err := q.GetTaskCostLimit(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && budget.Reached {
		return domain.ErrTaskCostLimitReached
	}
	if _, activeErr := q.GetActiveTaskOperation(ctx, string(id)); task.Lifecycle == string(domain.TaskOpen) && errors.Is(activeErr, sql.ErrNoRows) {
		stopped, err := q.ReviewArchiveStopped(ctx, id)
		if err != nil {
			return err
		}
		if stopped {
			return domain.ErrTaskUnsettled
		}
		confirmed, err := q.TaskGenerationStopConfirmed(ctx, id)
		if err != nil {
			return err
		}
		if confirmed {
			return domain.ErrTaskExecutionClosed
		}
	}
	interrupted, err := reviewInterrupted(ctx, q, id)
	if err != nil {
		return err
	}
	if interrupted {
		return domain.ErrTaskUnsettled
	}
	unsettled, err := taskHasUnsettledWork(ctx, q, id)
	if err != nil {
		return err
	}
	if unsettled {
		return domain.ErrTaskUnsettled
	}
	w := taskWorkflowFromRow(task)
	if err := reviewWorkflow(ctx, q, &w); err != nil {
		return err
	}
	if w.ReviewTarget == nil || !w.ReviewTarget.PR.Merged || !w.ReviewDelivered() {
		return domain.ErrTaskDeliveryUnaccepted
	}
	return nil
}

// ReviewAssignmentReady is a read-only preflight; lane release repeats the
// validation inside its write transaction to fence new work and review requests.
func (s *Store) ReviewAssignmentReady(ctx context.Context, id domain.SessionID) (bool, error) {
	err := validateReviewAssignment(ctx, s.qr, id)
	if errors.Is(err, domain.ErrTaskUnsettled) || errors.Is(err, domain.ErrTaskOperationActive) {
		return false, nil
	}
	return err == nil, err
}
func validateReviewAssignment(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	held, err := q.ReviewSettlementHeld(ctx, id)
	if err != nil {
		return err
	}
	if !held.Valid || held.Bool {
		return domain.ErrTaskUnsettled
	}

	task, err := q.GetTaskWorkflow(ctx, id)
	if err != nil {
		return err
	}
	if task.Lifecycle == string(domain.TaskOpen) {
		stopped, err := q.ReviewArchiveStopped(ctx, id)
		if err != nil {
			return err
		}
		if stopped {
			return domain.ErrTaskUnsettled
		}
		confirmed, err := q.TaskGenerationStopConfirmed(ctx, id)
		if err != nil {
			return err
		}
		if confirmed {
			return domain.ErrTaskUnsettled
		}
	}
	if _, err := q.GetActiveTaskOperation(ctx, string(id)); err == nil {
		return domain.ErrTaskOperationActive
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := requireReviewRequestExecution(ctx, q, id); err != nil {
		return err
	}
	interrupted, err := reviewInterrupted(ctx, q, id)
	if err != nil {
		return err
	}
	if interrupted {
		return domain.ErrTaskUnsettled
	}
	unsettled, err := taskHasUnsettledWork(ctx, q, id)
	if err != nil {
		return err
	}
	if unsettled {
		return domain.ErrTaskUnsettled
	}
	w := taskWorkflowFromRow(task)
	if err := reviewWorkflow(ctx, q, &w); err != nil {
		return err
	}
	if !w.ReviewDelivered() {
		return domain.ErrTaskUnsettled
	}
	return nil
}

func reviewInterrupted(ctx context.Context, q *gen.Queries, id domain.SessionID) (bool, error) {
	ids, err := q.ListReviewLiveMembers(ctx, id)
	if err != nil {
		return false, err
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return false, err
	}
	interrupted, err := q.ListInterruptedSessions(ctx, string(encoded))
	return len(interrupted) > 0, err
}

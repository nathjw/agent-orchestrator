package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func taskWorkflowFromRow(r gen.TaskWorkflow) domain.TaskWorkflow {
	return domain.TaskWorkflow{ReviewAutoArchiveOnMerge: r.ReviewAutoArchiveOnMerge, TaskID: domain.SessionID(r.TaskID), Lifecycle: domain.TaskLifecycle(r.Lifecycle), PreviousLifecycle: domain.TaskLifecycle(r.PreviousLifecycle), Epoch: r.Epoch, Revision: r.Revision, CompletionReason: r.CompletionReason, CompletedAt: nullTimeToTimePtr(r.CompletedAt), UpdatedAt: r.UpdatedAt}
}
func taskOperationFromRow(r gen.TaskOperation) domain.TaskOperation {
	return domain.TaskOperation{ID: r.ID, TaskID: domain.SessionID(r.TaskID), RequestID: r.RequestID, RequestHash: r.RequestHash, Command: domain.TaskCommand(r.Command), Phase: domain.TaskOperationPhase(r.Phase), Epoch: r.Epoch, Revision: r.Revision, Reason: r.Reason, Error: r.Error, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// GetTaskWorkflow reads lifecycle and active ownership in one snapshot.
func (s *Store) GetTaskWorkflow(ctx context.Context, id domain.SessionID) (domain.TaskWorkflow, bool, error) {
	// Read lifecycle and ownership from the same committed snapshot.
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return domain.TaskWorkflow{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	q := s.qr.WithTx(tx)
	row, err := q.GetTaskWorkflow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TaskWorkflow{}, false, nil
	}
	if err != nil {
		return domain.TaskWorkflow{}, false, err
	}
	result := taskWorkflowFromRow(row)
	if err := s.workflowStatus(ctx, q, &result); err != nil {
		return domain.TaskWorkflow{}, false, err
	}
	if err := reviewWorkflow(ctx, q, &result); err != nil {
		return domain.TaskWorkflow{}, false, err
	}
	result.PlanningResults, result.OutputReady, err = planningResults(ctx, q, row)
	if err != nil {
		return domain.TaskWorkflow{}, false, err
	}
	op, err := q.GetActiveTaskOperation(ctx, row.TaskID)
	if err == nil {
		value := taskOperationFromRow(op)
		result.Operation = &value
	} else if !errors.Is(err, sql.ErrNoRows) {
		return domain.TaskWorkflow{}, false, err
	}
	return result, true, tx.Commit()
}

// GetTaskOperation reads a retained operation by identity.
func (s *Store) GetTaskOperation(ctx context.Context, id string) (domain.TaskOperation, bool, error) {
	row, err := s.qr.GetTaskOperation(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TaskOperation{}, false, nil
	}
	return taskOperationFromRow(row), err == nil, err
}

// GetTaskOperationByRequest retrieves an idempotent command receipt.
func (s *Store) GetTaskOperationByRequest(ctx context.Context, id string) (domain.TaskOperation, bool, error) {
	row, err := s.qr.GetTaskOperationByRequest(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TaskOperation{}, false, nil
	}
	return taskOperationFromRow(row), err == nil, err
}

// ListActiveTaskOperations returns retained owners needing recovery.
func (s *Store) ListActiveTaskOperations(ctx context.Context) ([]domain.TaskOperation, error) {
	rows, err := s.qr.ListActiveTaskOperations(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]domain.TaskOperation, 0, len(rows))
	for _, row := range rows {
		result = append(result, taskOperationFromRow(row))
	}
	return result, nil
}

// Reserved operation reason, never accepted from a caller. Store the decision
// at reservation so retrying an older reopen cannot release a later Stop.
const reopenCancelledLead = "reopen_cancelled_queue_lead"

// BeginTaskOperation records intent before external effects. Exact retries
// recover the same operation. Revision covers changes by additional agents too.
func (s *Store) BeginTaskOperation(ctx context.Context, id domain.SessionID, requestID string, command domain.TaskCommand, reason string, expectedRevision int64, now time.Time) (domain.TaskOperation, bool, error) {
	if strings.TrimSpace(requestID) == "" || expectedRevision <= 0 || now.IsZero() {
		return domain.TaskOperation{}, false, errors.New("task operation requires request id, revision and timestamp")
	}
	ctx, release, err := s.acquireTaskPhysical(ctx, id)
	if err != nil {
		return domain.TaskOperation{}, false, err
	}
	defer release()
	if err := s.writeMu.LockContext(ctx); err != nil {
		return domain.TaskOperation{}, false, err
	}
	defer s.writeMu.Unlock()
	var result domain.TaskOperation
	created := false
	err = s.inTx(ctx, "begin task operation", func(q *gen.Queries) error {
		row, err := q.GetTaskWorkflow(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ports.ErrSessionNotFound
		}
		if err != nil {
			return err
		}
		hash := domain.TaskRequestHash(domain.SessionID(row.TaskID), command, reason, expectedRevision)
		old, err := q.GetTaskOperationByRequest(ctx, requestID)
		if err == nil {
			if old.RequestHash != hash {
				return domain.ErrTaskRequestConflict
			}
			result = taskOperationFromRow(old)
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if _, err = q.GetActiveTaskOperation(ctx, row.TaskID); err == nil {
			return domain.ErrTaskOperationActive
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if row.Revision != expectedRevision {
			return domain.ErrTaskChanged
		}
		if _, err = domain.PlanTaskTransition(taskWorkflowFromRow(row), command); err != nil {
			return err
		}
		if command == domain.TaskComplete || command == domain.TaskArchive {
			if err := checkWorkflowClosure(ctx, q, row.TaskID, requestID); err != nil {
				return err
			}
		}
		if reason == "review_merged" {
			if err := validateReviewArchive(ctx, q, domain.SessionID(row.TaskID)); err != nil {
				return err
			}
		}
		if command == domain.TaskComplete && row.Lifecycle == string(domain.TaskOpen) {
			if err := validateTaskCompletion(ctx, q, domain.SessionID(row.TaskID), reason); err != nil {
				return err
			}
		}
		if command == domain.TaskReopen && reason == reopenCancelledLead {
			return domain.ErrTaskRequestConflict
		}
		if command == domain.TaskReopen && taskworkflow.CancelledLeadReopen(ctx, id) {
			// A concurrent request may already have released the lead. Reject
			// stale intent before acquiring durable operation ownership.
			item, err := q.FindWorkQueueItemForSession(ctx, id)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if !item.CancelRequested || item.LeadSessionID != row.TaskID || item.State != "completed" || item.Phase != "completed" || item.Outcome != "cancelled" {
				return domain.ErrTaskChanged
			}
			reason = reopenCancelledLead
		}
		op, err := q.InsertTaskOperation(ctx, gen.InsertTaskOperationParams{ID: uuid.NewString(), TaskID: row.TaskID, RequestID: requestID, RequestHash: hash, Command: string(command), Epoch: row.Epoch, Reason: reason, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			return err
		}
		// Fence scheduler snapshots at reservation without claiming that a hold
		// took effect: cancellation before stopping must leave restoration intact.
		if command == domain.TaskHold && row.Lifecycle == string(domain.TaskOpen) {
			if err := q.FenceWorkQueueTaskHold(ctx, gen.FenceWorkQueueTaskHoldParams{TaskID: row.TaskID, Now: now}); err != nil {
				return err
			}
		}
		if err := q.SnapshotTaskOperationMembers(ctx, gen.SnapshotTaskOperationMembersParams{OperationID: op.ID, TaskID: domain.SessionID(row.TaskID)}); err != nil {
			return err
		}
		result = taskOperationFromRow(op)
		created = true
		return nil
	})
	return result, created && err == nil, err
}

// AdvanceTaskOperation records progress; success is reserved for the atomic lifecycle commit.
func (s *Store) AdvanceTaskOperation(ctx context.Context, id string, revision int64, phase domain.TaskOperationPhase, message string, now time.Time) (domain.TaskOperation, error) {
	var result domain.TaskOperation
	err := s.withTaskOperation(ctx, id, revision, func(ctx context.Context, q *gen.Queries, op gen.TaskOperation) error {
		if err := domain.ValidateTaskOperationAdvance(domain.TaskOperationPhase(op.Phase), phase); err != nil {
			return err
		}
		if op.Command == string(domain.TaskHold) && phase == domain.TaskOperationStopping {
			// From this durable boundary onward uncertainty retains ownership in
			// recovery. Record interruption before any stop can finish the root
			// request, never for a reservation that can still fail without effects.
			if err := q.RecordWorkQueueTaskHold(ctx, gen.RecordWorkQueueTaskHoldParams{TaskID: op.TaskID, OperationID: op.ID, Now: now}); err != nil {
				return err
			}
		}
		row, err := q.AdvanceTaskOperation(ctx, gen.AdvanceTaskOperationParams{ID: id, ExpectedRevision: revision, Phase: string(phase), Error: message, UpdatedAt: now})
		result = taskOperationFromRow(row)
		return err
	})
	return result, err
}

// External effects run between these short transactions. Durable ownership
// survives releasing the physical lock and restarting the daemon.
func (s *Store) withTaskOperation(ctx context.Context, id string, revision int64, fn func(context.Context, *gen.Queries, gen.TaskOperation) error) error {
	initial, err := s.qr.GetTaskOperation(ctx, id)
	if err != nil {
		return err
	}
	ctx, release, err := s.acquireTaskPhysical(ctx, domain.SessionID(initial.TaskID))
	if err != nil {
		return err
	}
	defer release()
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	err = s.inTx(ctx, "advance task operation", func(q *gen.Queries) error {
		op, err := q.GetTaskOperation(ctx, id)
		if err != nil {
			return err
		}
		if op.Revision != revision {
			return domain.ErrTaskChanged
		}
		if domain.TaskOperationPhase(op.Phase).Terminal() {
			return fmt.Errorf("task operation %s is terminal", id)
		}
		row, err := q.GetTaskWorkflow(ctx, domain.SessionID(op.TaskID))
		if err != nil {
			return err
		}
		if row.Epoch != op.Epoch {
			return domain.ErrTaskChanged
		}
		return fn(ctx, q, op)
	})
	if err == nil {
		s.taskMutations.Signal(domain.SessionID(initial.TaskID))
	}
	return err
}

// ListTaskOperationMembers reads the generations reserved by an operation.
func (s *Store) ListTaskOperationMembers(ctx context.Context, id string) ([]domain.TaskStoppedMember, error) {
	rows, err := s.qr.ListTaskOperationMembers(ctx, id)
	if err != nil {
		return nil, err
	}
	return taskStoppedMembers(rows), nil
}

// ListLatestTaskHoldMembers identifies generations stopped by the latest hold.
func (s *Store) ListLatestTaskHoldMembers(ctx context.Context, id domain.SessionID) ([]domain.TaskStoppedMember, error) {
	rows, err := s.qr.ListLatestTaskHoldMembers(ctx, string(id))
	if err != nil {
		return nil, err
	}
	members := taskStoppedMembers(rows)
	budget, err := s.qr.CurrentBudgetStoppedAgents(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, b := range budget {
		members = append(members, domain.TaskStoppedMember{OperationID: b.BreachID, SessionID: domain.SessionID(b.SessionID), RuntimeLaunchID: b.RuntimeLaunchID, ControllerGeneration: b.ControllerGeneration, Stopped: true})
	}
	return members, nil
}

func taskStoppedMembers(rows []gen.TaskOperationMember) []domain.TaskStoppedMember {
	result := make([]domain.TaskStoppedMember, 0, len(rows))
	for _, r := range rows {
		result = append(result, domain.TaskStoppedMember{OperationID: r.OperationID, SessionID: domain.SessionID(r.SessionID), RuntimeLaunchID: r.RuntimeLaunchID, ControllerGeneration: r.ControllerGeneration, Stopped: r.Stopped})
	}
	return result
}

// ConfirmTaskMemberStopped is called only after an adapter confirms this generation stopped.
// Idle and unknown probes are not stop acknowledgements.
func (s *Store) ConfirmTaskMemberStopped(ctx context.Context, member domain.TaskStoppedMember, revision int64) error {
	return s.withTaskOperation(ctx, member.OperationID, revision, func(ctx context.Context, q *gen.Queries, op gen.TaskOperation) error {
		if op.Phase != string(domain.TaskOperationStopping) && op.Phase != string(domain.TaskOperationRecovery) {
			return errors.New("task operation is not stopping")
		}
		count, err := q.ConfirmTaskOperationMemberStopped(ctx, gen.ConfirmTaskOperationMemberStoppedParams{OperationID: member.OperationID, SessionID: string(member.SessionID), RuntimeLaunchID: member.RuntimeLaunchID, ControllerGeneration: member.ControllerGeneration})
		if err != nil {
			return err
		}
		if count != 1 {
			return domain.ErrTaskStopUnconfirmed
		}
		return nil
	})
}

// CommitTaskOperation atomically verifies evidence, changes lifecycle and releases ownership.
func (s *Store) CommitTaskOperation(ctx context.Context, id string, revision int64, now time.Time) (domain.TaskWorkflow, error) {
	var result domain.TaskWorkflow
	var blocked bool
	var staleClosure bool
	err := s.withTaskOperation(ctx, id, revision, func(ctx context.Context, q *gen.Queries, op gen.TaskOperation) error {
		if op.Phase != string(domain.TaskOperationCommitting) {
			return errors.New("task operation is not committing")
		}
		row, err := q.GetTaskWorkflow(ctx, domain.SessionID(op.TaskID))
		if err != nil {
			return err
		}
		transition, err := domain.PlanTaskTransition(taskWorkflowFromRow(row), domain.TaskCommand(op.Command))
		if err != nil {
			return err
		}
		if transition.RequireStopped {
			stopped, err := q.TaskOperationMembersStopped(ctx, gen.TaskOperationMembersStoppedParams{OperationID: id, TaskID: domain.SessionID(op.TaskID)})
			if err != nil {
				return err
			}
			if !stopped.Valid || !stopped.Bool {
				return domain.ErrTaskStopUnconfirmed
			}
		}
		// A sibling can breach after reservation. Review readiness also
		// checks the budget, so retire these attempts before that broader
		// check can strand their ownership. A completed review needs no
		// further stops to archive. Other transitions must prove every
		// required generation stopped above before relinquishing ownership.
		if op.Command == string(domain.TaskComplete) || (op.Command == string(domain.TaskArchive) && op.Reason == "review_merged") {
			blocked, err = q.TaskCostBlocked(ctx, domain.SessionID(op.TaskID))
			if err != nil {
				return err
			}
			if blocked {
				_, err = q.AdvanceTaskOperation(ctx, gen.AdvanceTaskOperationParams{
					ID: id, ExpectedRevision: revision, Phase: string(domain.TaskOperationFailed),
					Error: domain.ErrTaskCostLimitReached.Error(), UpdatedAt: now,
				})
				return err
			}
		}
		if op.Command == string(domain.TaskComplete) || op.Command == string(domain.TaskArchive) {
			if err := checkWorkflowClosure(ctx, q, row.TaskID, op.RequestID); err != nil {
				if !errors.Is(err, domain.ErrTaskUnsettled) {
					return err
				}
				// Any required stops have been confirmed. Release the stale
				// operation so the newly admitted work can actually run.
				staleClosure = true
				_, err = q.AdvanceTaskOperation(ctx, gen.AdvanceTaskOperationParams{ID: id, ExpectedRevision: revision, Phase: string(domain.TaskOperationFailed), Error: err.Error(), UpdatedAt: now})
				return err
			}
		}
		if op.Reason == "review_merged" {
			if err := validateReviewArchive(ctx, q, domain.SessionID(op.TaskID)); err != nil {
				return err
			}
		}
		if transition.RequireStopped {
			if op.Command == string(domain.TaskStopAndArchive) || op.Command == string(domain.TaskHold) {
				if op.Command == string(domain.TaskHold) {
					// Also invalidate queue snapshots captured while stops were settling.
					if err := q.RecordWorkQueueTaskHold(ctx, gen.RecordWorkQueueTaskHoldParams{TaskID: op.TaskID, OperationID: op.ID, Now: now}); err != nil {
						return err
					}
				}
				taskID := domain.SessionID(op.TaskID)
				if err := q.CancelStoppedTaskPauses(ctx, gen.CancelStoppedTaskPausesParams{TaskID: taskID, Now: now}); err != nil {
					return err
				}
				if err := interruptStoppedTask(ctx, q, taskID, now); err != nil {
					return err
				}
			}
			unsettled, err := taskHasUnsettledWork(ctx, q, domain.SessionID(op.TaskID))
			if err != nil {
				return err
			}
			if unsettled {
				return domain.ErrTaskUnsettled
			}
		}
		if op.Command == string(domain.TaskComplete) && !transition.Noop {
			if err := validateTaskCompletion(ctx, q, domain.SessionID(op.TaskID), op.Reason); err != nil {
				return err
			}
		}
		if op.Command == string(domain.TaskReopen) && op.Reason == reopenCancelledLead {
			n, err := q.ReleaseCancelledQueueLead(ctx, gen.ReleaseCancelledQueueLeadParams{TaskID: op.TaskID, Now: now})
			if err != nil {
				return err
			}
			if n != 1 {
				return domain.ErrTaskChanged
			}
		}
		if !transition.Noop {
			previous := row.PreviousLifecycle
			if transition.Next == domain.TaskArchived && row.Lifecycle != string(domain.TaskArchived) {
				previous = row.Lifecycle
			}
			epoch := row.Epoch
			if transition.NewEpoch {
				epoch++
			}
			completedAt, reason := row.CompletedAt, row.CompletionReason
			deliveryAfter := row.DeliveryAfter
			if transition.Next == domain.TaskCompleted && row.Lifecycle == string(domain.TaskOpen) {
				completedAt = sql.NullTime{Time: now, Valid: true}
				reason = op.Reason
			}
			if transition.Next == domain.TaskOpen {
				completedAt = sql.NullTime{}
				reason = ""
				// A new work epoch cannot consume the previous epoch's delivery.
				// History-only restore to completed keeps its original evidence.
				if transition.NewEpoch {
					deliveryAfter = sql.NullTime{Time: now, Valid: true}
				}
			}
			_, err = q.UpdateTaskWorkflow(ctx, gen.UpdateTaskWorkflowParams{TaskID: op.TaskID, ExpectedRevision: row.Revision, Lifecycle: string(transition.Next), PreviousLifecycle: previous, Epoch: epoch, CompletionReason: reason, CompletedAt: completedAt, DeliveryAfter: deliveryAfter, UpdatedAt: now})
			if err != nil {
				return err
			}
			if err := q.ProjectTaskLifecycleToSession(ctx, gen.ProjectTaskLifecycleToSessionParams{TaskID: domain.SessionID(op.TaskID), Archived: transition.Next == domain.TaskArchived, UpdatedAt: now, AdvanceGeneration: boolInt64(transition.NewEpoch)}); err != nil {
				return err
			}
		}
		if _, err = q.AdvanceTaskOperation(ctx, gen.AdvanceTaskOperationParams{ID: id, ExpectedRevision: revision, Phase: string(domain.TaskOperationSucceeded), UpdatedAt: now}); err != nil {
			return err
		}
		row, err = q.GetTaskWorkflow(ctx, domain.SessionID(op.TaskID))
		result = taskWorkflowFromRow(row)
		if err != nil {
			return err
		}
		result.PlanningResults, result.OutputReady, err = planningResults(ctx, q, row)
		if err != nil {
			return err
		}
		return reviewWorkflow(ctx, q, &result)
	})
	if err == nil && staleClosure {
		return result, domain.ErrTaskChanged
	}
	if err == nil && blocked {
		return result, domain.ErrTaskCostLimitReached
	}
	return result, err
}

func validateTaskCompletion(ctx context.Context, q *gen.Queries, id domain.SessionID, reason string) error {
	if err := requireBudgetOpen(ctx, q, id); err != nil {
		return err
	}
	unsettled, err := taskHasUnsettledWork(ctx, q, id)
	if err != nil {
		return err
	}
	if unsettled {
		return domain.ErrTaskUnsettled
	}
	rec, err := q.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if rec.TaskType == string(domain.TaskPlanning) {
		return validatePlanningCompletion(ctx, q, id, reason)
	}
	switch reason {
	case "review_merged":
		return validateReviewArchive(ctx, q, id)
	case "accepted":
		return nil
	case "prs_settled":
		settled, err := taskDeliveryPRsSettled(ctx, q, id)
		if err != nil {
			return err
		}
		if settled {
			return nil
		}
	}
	return domain.ErrTaskDeliveryUnaccepted
}

func boolInt64(v bool) int64 {
	if v {
		return 1
	}
	return 0
}

// taskDeliveryPRsSettled is shared by candidate selection and both command
// validations. Compare typed times here: SQLite's date functions do not parse
// every time.Time encoding retained in existing databases.
func taskDeliveryPRsSettled(ctx context.Context, q *gen.Queries, id domain.SessionID) (bool, error) {
	task, err := q.GetTaskWorkflow(ctx, id)
	if err != nil {
		return false, err
	}
	prs, err := q.ListTaskDeliveryPRs(ctx, id)
	if err != nil {
		return false, err
	}
	evidence := make([]workflow.CompletionPR, len(prs))
	for n, pr := range prs {
		mergedAt := pr.MergedAtProvider
		if !mergedAt.Valid {
			mergedAt = pr.StateChangedAt
		}
		evidence[n] = workflow.CompletionPR{Merged: pr.IsMerged != 0, Closed: pr.IsClosed != 0, MergedAt: mergedAt.Time, TimeKnown: mergedAt.Valid}
	}
	return workflow.PRsSettled(evidence, task.DeliveryAfter.Time, task.DeliveryAfter.Valid).OK(), nil
}

// WorkflowCompletionEligible excludes known outstanding task work before
// requesting shutdown. Do not include workflow commands in that check.
// The reducer must be able to refresh its own pending final command. Its
// obligations are checked at claim and again by lifecycle admission/commit.
func (s *Store) WorkflowCompletionEligible(ctx context.Context, id domain.SessionID) (bool, error) {
	ids, err := s.qr.ListTaskCompletionCandidates(ctx)
	if err != nil || !slices.Contains(ids, string(id)) {
		return false, err
	}
	settled, err := taskDeliveryPRsSettled(ctx, s.qr, id)
	if err != nil || !settled {
		return false, err
	}
	busy, err := taskHasUnsettledWork(ctx, s.qr, id)
	if errors.Is(err, domain.ErrTaskUnsettled) {
		return false, nil
	}
	return !busy && err == nil, err
}

// ListTaskCompletionCandidates filters the SQL preselection with the same
// delivery policy used by the command. Admission revalidates after this read.
func (s *Store) ListTaskCompletionCandidates(ctx context.Context) ([]domain.SessionID, error) {
	ids, err := s.qr.ListTaskCompletionCandidates(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]domain.SessionID, 0, len(ids))
	for _, id := range ids {
		accepted, err := taskDeliveryPRsSettled(ctx, s.qr, domain.SessionID(id))
		if errors.Is(err, sql.ErrNoRows) {
			continue // history may have been deleted since preselection
		}
		if err != nil {
			return nil, err
		}
		if accepted {
			if err := checkWorkflowClosure(ctx, s.qr, id, ""); errors.Is(err, domain.ErrTaskUnsettled) {
				continue
			} else if err != nil {
				return nil, err
			}
			result = append(result, domain.SessionID(id))
		}
	}
	return result, nil
}

// SetReviewAutoArchive is independent of Auto Merge and can be revoked while
// stopped or cost-held. Revision and operation ownership still apply.
func (s *Store) SetReviewAutoArchive(ctx context.Context, id domain.SessionID, enabled bool, revision int64) (domain.TaskWorkflow, error) {
	scoped, release, err := s.TryAcquireTaskMutation(ctx, id)
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	defer release()
	err = s.taskWrite(scoped, id, func(ctx context.Context, q *gen.Queries) error {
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
		if task.Revision != revision {
			return domain.ErrTaskChanged
		}
		return q.UpdateTaskReviewArchivePreference(ctx, gen.UpdateTaskReviewArchivePreferenceParams{TaskID: string(id), ReviewAutoArchiveOnMerge: enabled, UpdatedAt: time.Now().UTC()})
	})
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	task, _, err := s.GetTaskWorkflow(ctx, id)
	return task, err
}

// Initial review preferences use the same transition authority as later edits.
func setInitialReviewArchivePreference(ctx context.Context, q *gen.Queries, rec domain.SessionRecord) error {
	if rec.InitialReviewArchive == nil {
		return nil
	}
	return q.UpdateTaskReviewArchivePreference(ctx, gen.UpdateTaskReviewArchivePreferenceParams{TaskID: string(rec.ID), ReviewAutoArchiveOnMerge: *rec.InitialReviewArchive, UpdatedAt: time.Now().UTC()})
}

// Interrupt accepted and still-unbound inputs only after the stop is confirmed.
// Pauses and lifecycle transitions remain the responsibility of their owners.
func interruptStoppedTask(ctx context.Context, q *gen.Queries, taskID domain.SessionID, now time.Time) error {
	// Spawn can finish before coordination binds its deferred input.
	// Capture that exact client-request identity before settling the
	// stopped task, so the pending prompt cannot survive the hold.
	spawns, err := q.ListStoppedTaskUnboundSpawns(ctx, taskID)
	if err != nil {
		return err
	}
	for _, spawn := range spawns {
		if _, err := q.SetCoordinationTarget(ctx, gen.SetCoordinationTargetParams{ID: spawn.RequestID, TargetSessionID: string(spawn.SessionID), TargetMode: string(domain.NormalizeSessionMode(spawn.Mode)), UpdatedAt: now}); err != nil {
			return err
		}
		if err := captureCoordinationRecipient(ctx, q, spawn.RequestID, spawn.SessionID); err != nil {
			return err
		}
	}
	if err := q.SettleStoppedTaskCoordination(ctx, gen.SettleStoppedTaskCoordinationParams{TaskID: taskID, Now: sql.NullTime{Time: now, Valid: true}}); err != nil {
		return err
	}
	if err := q.SuppressStoppedTaskCallbacks(ctx, gen.SuppressStoppedTaskCallbacksParams{TaskID: taskID, Now: now}); err != nil {
		return err
	}
	if err := q.RejectStoppedTaskEdits(ctx, gen.RejectStoppedTaskEditsParams{TaskID: taskID, Now: sql.NullTime{Time: now, Valid: true}}); err != nil {
		return err
	}
	if err := q.RejectStoppedTaskSteers(ctx, gen.RejectStoppedTaskSteersParams{TaskID: taskID, Now: sql.NullTime{Time: now, Valid: true}}); err != nil {
		return err
	}
	return nil
}

// SwitchToImplementation starts a fresh delivery cycle in the same checkout.
// Generic session writes still cannot change task type. Queue admission owns
// the saved workflow for its lead, including while the lead is being bound.
func (s *Store) SwitchToImplementation(ctx context.Context, id domain.SessionID, revision int64) error {
	return s.SwitchWorkflow(ctx, id, revision, "")
}

func switchSelection(rec domain.SessionRecord, ref string) workflow.Selection {
	return workflow.Selection{Ref: ref, Harness: string(rec.Harness), Model: rec.Metadata.Model, Effort: rec.Metadata.Effort, Permissions: string(rec.Metadata.Permissions)}
}

func switchCandidate(ctx context.Context, q *gen.Queries, id domain.SessionID, revision int64) (gen.GetSessionRow, gen.TaskWorkflow, error) {
	var task gen.TaskWorkflow
	rec, err := q.GetSession(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return rec, task, ports.ErrSessionNotFound
	}
	if err != nil {
		return rec, task, err
	}
	if rec.Kind != domain.KindWorker || rec.TaskParentID.Valid || rec.TaskType != string(domain.TaskPlanning) {
		return rec, task, domain.ErrTaskTypeIneligible
	}
	task, err = q.GetTaskWorkflow(ctx, id)
	if err != nil {
		return rec, task, err
	}
	if task.Revision != revision {
		return rec, task, domain.ErrTaskChanged
	}
	if rec.IsTerminated {
		return rec, task, domain.ErrTaskExecutionClosed
	}
	return rec, task, nil
}

func (s *Store) SwitchWorkflow(ctx context.Context, id domain.SessionID, revision int64, ref string) error {
	// Native resolution may start a CLI and query the account catalogue.
	// Hold neither the task mutation lease nor SQLite's writer during I/O.
	var launch domain.WorkflowLaunch
	var selection workflow.Selection
	var project domain.ProjectID
	var sessionRevision int64
	if ref != "" {
		rec, _, err := switchCandidate(ctx, s.qr, id, revision)
		if err != nil {
			return err
		}
		record := rowToRecord(rec)
		selection = switchSelection(record, ref)
		project, sessionRevision = record.ProjectID, rec.Revision
		candidate := selection
		candidate.Review = &workflow.ReviewerSelection{AutoReview: &record.AutoReviewEnabled, Worker: selection.Harness, Override: &domain.ReviewerConfig{Harness: record.ReviewerHarness, AgentConfig: record.ReviewerConfig}}
		launch, err = s.ResolveWorkflow(ctx, project, candidate)
		if err != nil {
			return err
		}
	}
	scoped, release, err := s.TryAcquireTaskMutation(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	return s.taskWrite(scoped, id, func(ctx context.Context, q *gen.Queries) error {
		rec, task, err := switchCandidate(ctx, q, id, revision)
		if err != nil {
			return err
		}
		record := rowToRecord(rec)
		if ref != "" && (rec.Revision != sessionRevision || record.ProjectID != project || switchSelection(record, ref) != selection) {
			return domain.ErrTaskChanged
		}
		if err := requireTaskExecution(ctx, q, id); err != nil {
			return err
		}
		if _, err := q.FindWorkQueueItemForSession(ctx, id); err == nil {
			return domain.ErrWorkQueueConflict
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		busy, err := q.TaskMembersBusyForWorkflowChange(ctx, id)
		if err != nil {
			return err
		}
		if busy {
			return domain.ErrTaskUnsettled
		}
		unsettled, err := taskHasUnsettledWork(ctx, q, id)
		if err != nil {
			return err
		}
		if unsettled {
			return domain.ErrTaskUnsettled
		}
		// Never activate a previously masked opt-in as a side effect.
		merge, err := q.GetTaskAutoMerge(ctx, task.TaskID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if merge.Enabled {
			if err := q.SetTaskAutoMerge(ctx, gen.SetTaskAutoMergeParams{TaskID: task.TaskID, State: "off", Reason: "Daemon Auto Merge is off"}); err != nil {
				return err
			}
		}
		now := time.Now().UTC()
		_, err = q.UpdateTaskWorkflow(ctx, gen.UpdateTaskWorkflowParams{
			TaskID: task.TaskID, ExpectedRevision: revision, Lifecycle: task.Lifecycle,
			PreviousLifecycle: task.PreviousLifecycle, Epoch: task.Epoch + 1,
			DeliveryAfter: sql.NullTime{Time: now, Valid: true}, UpdatedAt: now,
		})
		if err != nil {
			return err
		}
		if err := q.ResetPlanningOwner(ctx, string(id)); err != nil {
			return err
		}
		if ref != "" {
			record.WorkflowRef, record.WorkflowLaunch, record.TaskType = ref, launch, domain.TaskImplementation
			if err = selectWorkflow(ctx, q, record, true); err != nil {
				return err
			}
		}
		return q.SwitchPlanningTaskToImplementation(ctx, gen.SwitchPlanningTaskToImplementationParams{TaskID: id, Now: now})
	})
}

package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// AcquireTaskMutation resolves immutable task membership before acquiring the
// shared write boundary. A missing session keeps its own key so deletion and
// failed lookups cannot accidentally acquire a different task's authority.
// Acquire this before service/controller locks, never while holding writeMu.
type taskOperationKey struct{}
type taskOperationAuthority struct {
	id    string
	task  domain.SessionID
	epoch int64
}

func (s *Store) taskRoot(ctx context.Context, id domain.SessionID) (domain.SessionID, error) {
	parent, err := s.preparedReads.GetSessionTaskParent(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err == nil && parent.Valid {
		return domain.SessionID(parent.String), nil
	}
	return id, nil
}

// TaskOperationContext carries a durable operation's identity between short
// mutations and external effects. Every acquisition revalidates it in storage;
// a retained context cannot authorize work after the operation finishes.
func (s *Store) TaskOperationContext(ctx context.Context, id string) (context.Context, error) {
	op, err := s.qr.GetTaskOperation(ctx, id)
	if err != nil {
		return nil, err
	}
	if domain.TaskOperationPhase(op.Phase).Terminal() {
		return nil, domain.ErrTaskChanged
	}
	return context.WithValue(ctx, taskOperationKey{}, taskOperationAuthority{id: id, task: domain.SessionID(op.TaskID), epoch: op.Epoch}), nil
}

func (s *Store) acquireTaskPhysical(ctx context.Context, id domain.SessionID) (context.Context, func(), error) {
	root, err := s.taskRoot(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return s.taskMutations.Acquire(ctx, root)
}

// AcquireTaskMutation waits for exclusive mutation ownership of the resolved task.
func (s *Store) AcquireTaskMutation(ctx context.Context, id domain.SessionID) (context.Context, func(), error) {
	root, err := s.taskRoot(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	// Already admitted observations may make nested narrow writes. Preserve the
	// scope validation in Acquire, including rejection after release.
	if s.taskMutations.Owns(ctx, root) {
		return s.taskMutations.Acquire(ctx, root)
	}
	for {
		changed, unwatch := s.taskMutations.Watch(root)
		scoped, release, err := s.taskMutations.Acquire(ctx, root)
		if err != nil {
			unwatch()
			return nil, nil, err
		}
		op, err := s.qr.GetActiveTaskOperation(scoped, string(root))
		owner, hasOwner := ctx.Value(taskOperationKey{}).(taskOperationAuthority)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			release()
			unwatch()
			return nil, nil, err
		}
		if hasOwner {
			if err != nil || owner.task != root || owner.id != op.ID || owner.epoch != op.Epoch {
				release()
				unwatch()
				return nil, nil, domain.ErrTaskChanged
			}
			unwatch()
			return scoped, release, nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			unwatch()
			return scoped, release, nil
		}
		release()
		// Other daemon-owned processes have independent in-memory gates. A
		// bounded recheck observes their durable commits without holding a DB
		// connection or relying on an in-process notification.
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-changed:
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			unwatch()
			return nil, nil, ctx.Err()
		}
		timer.Stop()
		unwatch()
	}
}

// TryAcquireTaskMutation serializes short writes but never waits for a durable
// operation to finish. Callers holding local service leases and shared pollers
// must return/retry on ErrTaskOperationActive. Writers still validate ownership
// in their transaction, including against other database connections.
func (s *Store) TryAcquireTaskMutation(ctx context.Context, id domain.SessionID) (context.Context, func(), error) {
	scoped, release, err := s.acquireTaskPhysical(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if err := verifyWorkQueueRestoration(scoped, s.qr); err != nil {
		release()
		return nil, nil, err
	}
	if err := verifyTaskMutation(scoped, s.qr, id); err != nil {
		release()
		return nil, nil, err
	}
	return scoped, release, nil
}

// AcquireTaskObservation admits only callbacks for the current execution
// generation. These acknowledgements must progress while a durable operation
// drains/stops that execution. They cannot publish facts into a closed task.
func (s *Store) AcquireTaskObservation(ctx context.Context, id domain.SessionID, launch, generation string) (context.Context, func(), error) {
	scoped, release, err := s.acquireTaskPhysical(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	row, err := s.preparedReads.GetSession(scoped, id)
	if err == nil {
		if domain.NormalizeSessionMode(row.SessionMode) == domain.SessionModeChat {
			if generation == "" || row.ControllerGeneration != generation {
				err = domain.ErrSessionChanged
			}
		} else if row.RuntimeLaunchID != launch || generation != "" {
			err = domain.ErrSessionChanged
		}
	}
	if err == nil {
		err = requireTaskObservation(scoped, s.qr, id)
	}
	if err != nil {
		release()
		return nil, nil, err
	}
	return scoped, release, nil
}

// MutateSessionRecord applies a synchronous transformation to a fresh record
// under task ownership and one writer transaction. The callback may only edit
// the supplied record; it must not perform I/O or call back into the store.
// Changed=false is a no-op, including the revision and CDC stream.
func (s *Store) MutateSessionRecord(ctx context.Context, id domain.SessionID, mutate func(*domain.SessionRecord) (bool, error)) (domain.SessionRecord, error) {
	return s.mutateSessionRecord(ctx, id, mutate, nil)
}

// MutateSessionRecordWithLaunchOptions keeps provider ownership and its launch
// configuration atomic while reducing from current user and lifecycle facts.
func (s *Store) MutateSessionRecordWithLaunchOptions(ctx context.Context, id domain.SessionID, mutate func(*domain.SessionRecord) (bool, error), options domain.AgentLaunchOptions) (domain.SessionRecord, error) {
	return s.mutateSessionRecord(ctx, id, mutate, &options)
}

func (s *Store) mutateSessionRecord(ctx context.Context, id domain.SessionID, mutate func(*domain.SessionRecord) (bool, error), options *domain.AgentLaunchOptions) (domain.SessionRecord, error) {
	ctx, release, err := s.AcquireTaskMutation(ctx, id)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	defer release()
	if err := s.writeMu.LockContext(ctx); err != nil {
		return domain.SessionRecord{}, err
	}
	defer s.writeMu.Unlock()
	var result domain.SessionRecord
	err = s.inTx(ctx, "mutate session", func(q *gen.Queries) error {
		if err := verifyTaskMutation(ctx, q, id); err != nil {
			return err
		}
		row, err := q.GetSession(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return ports.ErrSessionNotFound
		}
		if err != nil {
			return err
		}
		result = rowToRecord(row)
		changed, err := mutate(&result)
		if err != nil || !changed {
			result = rowToRecord(row)
			return err
		}
		if result.ID != id || result.Revision != row.Revision || result.TaskParentID != domain.SessionID(row.TaskParentID.String) {
			return errors.New("session mutation cannot change identity or revision")
		}
		if err := updateSessionRow(ctx, q, result); err != nil {
			return err
		}
		if options != nil {
			if err := q.SetSessionLaunchOptions(ctx, gen.SetSessionLaunchOptionsParams{ID: id, LaunchOptions: encodeLaunchOptions(*options)}); err != nil {
				return err
			}
		}
		current, err := q.GetSession(ctx, id)
		if err != nil {
			return err
		}
		result = rowToRecord(current)
		return nil
	})
	return result, err
}

// verifyTaskMutation runs in the same writer transaction as the mutation. The
// process-local gate is an admission optimization, not the cross-process fence.
func verifyTaskMutation(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	task, err := q.GetTaskWorkflow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} // ordinary not-found semantics belong to the writer
	if err != nil {
		return err
	}
	op, err := q.GetActiveTaskOperation(ctx, task.TaskID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	owner, hasOwner := ctx.Value(taskOperationKey{}).(taskOperationAuthority)
	if hasOwner {
		if err != nil || owner.id != op.ID || string(owner.task) != task.TaskID || owner.epoch != op.Epoch {
			return domain.ErrTaskChanged
		}
		return nil
	}
	if err == nil {
		return domain.ErrTaskOperationActive
	}
	return nil
}

// taskWrite serializes and validates a narrow task mutation inside the writer
// transaction, including writers using another Store/daemon-host connection.
func taskWrite[T any](ctx context.Context, s *Store, id domain.SessionID, fn func(context.Context, *gen.Queries) (T, error)) (T, error) {
	var result T
	scoped, release, err := s.AcquireTaskMutation(ctx, id)
	if err != nil {
		return result, err
	}
	defer release()
	if err := s.writeMu.LockContext(scoped); err != nil {
		return result, err
	}
	defer s.writeMu.Unlock()
	err = s.inTx(scoped, "mutate task", func(q *gen.Queries) error {
		if err := verifyTaskMutation(scoped, q, id); err != nil {
			return err
		}
		var err error
		result, err = fn(scoped, q)
		return err
	})
	return result, err
}

func (s *Store) taskWrite(ctx context.Context, id domain.SessionID, fn func(context.Context, *gen.Queries) error) error {
	_, err := taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (struct{}, error) { return struct{}{}, fn(ctx, q) })
	return err
}

func requireTaskObservation(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	task, err := q.GetTaskWorkflow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		row, readErr := q.GetSession(ctx, id)
		if readErr == nil && row.AutomationInvocation && !row.IsTerminated && row.AutomationRunID != nil {
			run, err := q.GetAutomationRun(ctx, *row.AutomationRunID)
			if err != nil {
				return err
			}
			if !run.StopRequested && (run.Status == domain.AutomationRunSpawning || run.Status == domain.AutomationRunRunning) {
				return nil
			}
			return domain.ErrTaskExecutionClosed
		}
		if readErr == nil && row.Kind == domain.KindOrchestrator {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if task.Lifecycle != string(domain.TaskOpen) {
		return domain.ErrTaskExecutionClosed
	}
	// A stop receipt closes this generation even while other members are still
	// stopping. Late activity/provider callbacks cannot revive confirmed work.
	stopped, err := q.TaskGenerationStopConfirmed(ctx, id)
	if err != nil {
		return err
	}
	if stopped {
		return domain.ErrTaskExecutionClosed
	}
	return nil
}

func requireBudgetOpen(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	held, err := q.TaskCostBlocked(ctx, id)
	if err != nil {
		return err
	}
	if held {
		return domain.ErrTaskCostLimitReached
	}
	return nil
}

func requireTaskExecution(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	if err := verifyWorkQueueRestoration(ctx, q); err != nil {
		return err
	}
	if err := requireBudgetOpen(ctx, q, id); err != nil {
		return err
	}
	if err := requireTaskObservation(ctx, q, id); err != nil {
		return err
	}
	task, err := q.GetTaskWorkflow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} // Observation proved an orchestrator or active scheduler owner.
	if err != nil {
		return err
	}
	if _, err = q.GetActiveTaskOperation(ctx, task.TaskID); err == nil {
		return domain.ErrTaskOperationActive
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// taskPolicyWrite gives one interactive edit time to wait through brief
// writer contention. Earlier caller deadlines and durable task ownership
// still apply. Background budget scans keep their short per-task slice.
func taskPolicyWrite[T any](ctx context.Context, s *Store, id domain.SessionID, fn func(context.Context, *gen.Queries) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, fn)
}

// taskExecutionWrite is used at dispatch boundaries which already hold a
// controller lease. It refuses a competing durable owner instead of waiting
// while retaining a lease that the owner needs to drain.
func taskExecutionWrite[T any](ctx context.Context, s *Store, id domain.SessionID, fn func(context.Context, *gen.Queries) (T, error)) (T, error) {
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return requireTaskExecution(ctx, q, id) }, fn)
}

// A service already holding its specialist mutex must never wait for the task
// owner while that owner is draining the service. Return a retryable conflict.
func taskWriteUnderLease[T any](ctx context.Context, s *Store, id domain.SessionID, admit func(context.Context, *gen.Queries) error, fn func(context.Context, *gen.Queries) (T, error)) (T, error) {
	var result T
	scoped, release, err := s.acquireTaskPhysical(ctx, id)
	if err != nil {
		return result, err
	}
	defer release()
	if err := s.writeMu.LockContext(scoped); err != nil {
		return result, err
	}
	defer s.writeMu.Unlock()
	err = s.inTx(scoped, "admit task execution", func(q *gen.Queries) error {
		if err := admit(scoped, q); err != nil {
			return err
		}
		result, err = fn(scoped, q)
		return err
	})
	return result, err
}

func requireConversationExecution(ctx context.Context, q *gen.Queries, conversationID string) error {
	conv, err := q.SelectConversationByID(ctx, conversationID)
	if err != nil {
		return err
	}
	if conv.CurrentSessionID != nil {
		return requireTaskExecution(ctx, q, *conv.CurrentSessionID)
	}
	if conv.CurrentReviewID.Valid {
		review, err := q.GetReviewByID(ctx, conv.CurrentReviewID.String)
		if err != nil {
			return err
		}
		return requireTaskExecution(ctx, q, review.SessionID)
	}
	return domain.ErrTaskExecutionClosed
}

// taskAcknowledgementWrite admits settlement of an existing immutable receipt
// while a durable owner drains work. Callers must use a receipt/generation CAS
// and must never create work or move a settled receipt back to running.
func taskAcknowledgementWrite[T any](ctx context.Context, s *Store, id domain.SessionID, fn func(context.Context, *gen.Queries) (T, error)) (T, error) {
	return taskWriteUnderLease(ctx, s, id, func(context.Context, *gen.Queries) error { return nil }, fn)
}

func (s *Store) acquireTaskPhysicalMany(ctx context.Context, ids ...domain.SessionID) (context.Context, func(), error) {
	roots := make([]domain.SessionID, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		root, err := s.taskRoot(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		roots = append(roots, root)
	}
	return s.taskMutations.AcquireMany(ctx, roots)
}

// Conversation ownership is immutable for a controller epoch. History without
// a current controller has no execution owner; new input still requires the
// explicit requireConversationExecution check inside its transaction.
func (s *Store) acquireConversationPhysical(ctx context.Context, id string) (context.Context, func(), error) {
	if q, ok := ctx.Value(conversationProjectionTxKey{}).(*gen.Queries); ok && q != nil {
		return ctx, func() {}, nil
	}
	conv, err := s.qr.SelectConversationByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if conv.CurrentSessionID != nil {
		return s.acquireTaskPhysical(ctx, *conv.CurrentSessionID)
	}
	if conv.CurrentReviewID.Valid {
		review, err := s.qr.GetReviewByID(ctx, conv.CurrentReviewID.String)
		if err != nil {
			return nil, nil, err
		}
		return s.acquireTaskPhysical(ctx, review.SessionID)
	}
	return ctx, func() {}, nil
}
func requireConversationMutation(ctx context.Context, q *gen.Queries, id string) error {
	conv, err := q.SelectConversationByID(ctx, id)
	if err != nil {
		return err
	}
	if conv.CurrentSessionID != nil {
		return verifyTaskMutation(ctx, q, *conv.CurrentSessionID)
	}
	if conv.CurrentReviewID.Valid {
		review, err := q.GetReviewByID(ctx, conv.CurrentReviewID.String)
		if err != nil {
			return err
		}
		return verifyTaskMutation(ctx, q, review.SessionID)
	}
	return nil
}

package store

import (
	"context"
	"database/sql"
	"errors"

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
	row, err := s.qr.GetSession(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if err == nil && row.TaskParentID.Valid {
		return domain.SessionID(row.TaskParentID.String), nil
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
		select {
		case <-changed:
			unwatch()
		case <-ctx.Done():
			unwatch()
			return nil, nil, ctx.Err()
		}
	}
}

// AcquireTaskObservation admits only callbacks for the current execution
// generation. These acknowledgements must progress while a durable operation
// drains/stops that execution. They cannot publish facts into a closed task.
func (s *Store) AcquireTaskObservation(ctx context.Context, id domain.SessionID, launch, generation string) (context.Context, func(), error) {
	scoped, release, err := s.acquireTaskPhysical(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	row, err := s.qr.GetSession(scoped, id)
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
		task, taskErr := s.qr.GetTaskWorkflow(scoped, id)
		err = taskErr
		if err == nil && task.Lifecycle != string(domain.TaskOpen) {
			err = domain.ErrTaskExecutionClosed
		}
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

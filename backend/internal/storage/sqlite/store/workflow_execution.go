package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// WorkflowWrite serializes short journal transactions with task mutations.
// Receipts and observations must remain writable behind execution fences.
func (s *Store) WorkflowWrite(ctx context.Context, root domain.SessionID, fn func(*gen.Queries) error) error {
	_, err := taskWriteUnderLease(ctx, s, root, func(context.Context, *gen.Queries) error { return nil }, func(_ context.Context, q *gen.Queries) (struct{}, error) {
		return struct{}{}, fn(q)
	})
	return err
}

func (s *Store) WorkflowDue(ctx context.Context, now int64) ([]gen.WorkflowDueRow, error) {
	return s.qr.WorkflowDue(ctx, now)
}
func (s *Store) WorkflowTimer(ctx context.Context) (int64, error) { return s.qr.WorkflowTimer(ctx) }

// WorkflowLeadHeld checks the same lead input fences for host admission
// and for a reserved task agent resuming inside a writer transaction.
func WorkflowLeadHeld(ctx context.Context, q *gen.Queries, id domain.SessionID) (bool, error) {
	if paused, err := q.CooperativePauseActive(ctx, string(id)); err != nil || paused {
		return paused, err
	}
	ids, err := json.Marshal([]domain.SessionID{id})
	if err != nil {
		return false, err
	}
	stopped, err := q.ListInterruptedSessions(ctx, string(ids))
	return len(stopped) > 0, err
}

func (s *Store) WorkflowLeadHeld(ctx context.Context, id domain.SessionID) (bool, error) {
	return WorkflowLeadHeld(ctx, s.qr, id)
}

// AdmitWorkflow rechecks the same durable gates as other task writers.
func AdmitWorkflow(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	if err := requireTaskExecution(ctx, q, id); err != nil {
		return err
	}
	return checkWorkflowLock(ctx, q, id)
}

// AdmitCompletedDelivery permits evidence refresh only. The run remains
// closed to dispatch and the queue still rechecks admission at consumption.
func AdmitCompletedDelivery(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	task, err := q.GetTaskWorkflow(ctx, id)
	if err != nil {
		return err
	}
	if task.Lifecycle != string(domain.TaskCompleted) {
		return domain.ErrTaskExecutionClosed
	}
	if _, err = q.GetActiveTaskOperation(ctx, task.TaskID); err == nil {
		return domain.ErrTaskOperationActive
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err = requireBudgetOpen(ctx, q, id); err != nil {
		return err
	}
	return checkWorkflowLock(ctx, q, id)
}

func checkWorkflowLock(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	locked, err := q.WorkflowExecutionLocked(ctx, id)
	if err != nil {
		return err
	}
	if locked {
		return domain.ErrTaskExecutionClosed
	}
	return nil
}

func checkWorkflowClosure(ctx context.Context, q *gen.Queries, id, request string) error {
	busy, err := q.WorkflowObligations(ctx, gen.WorkflowObligationsParams{Root: id, RequestID: request})
	if err != nil {
		return err
	}
	if busy {
		return domain.ErrTaskUnsettled
	}
	return nil
}

func (s *Store) CheckWorkflowClosure(ctx context.Context, id domain.SessionID, request string) error {
	return checkWorkflowClosure(ctx, s.qr, string(id), request)
}

// CheckWorkflowContract binds the trusted registry result to the approved
// queue policy. An arbitrary document signal of another type cannot deliver.
func CheckWorkflowContract(ctx context.Context, q *gen.Queries, id, result, snapshot string) error {
	row, err := q.GetWorkQueueItem(ctx, id)
	if err != nil {
		return err
	}
	var settings struct{ WorkflowSnapshot string }
	if err := json.Unmarshal([]byte(row.SettingsJson), &settings); err != nil {
		return err
	}
	if settings.WorkflowSnapshot != snapshot || row.State != "in_progress" {
		return domain.ErrWorkQueueConflict
	}
	item, err := itemFromGen(row)
	if err != nil {
		return err
	}
	expected := "ReadyProof"
	if item.Settings.AutoMerge {
		expected = "MergeProof"
	}
	if item.Settings.TaskType == domain.TaskPlanning && !item.Settings.AutoMerge {
		expected = "Acceptance"
	} else if item.Settings.TaskType.WithDefault() != domain.TaskImplementation {
		return domain.ErrWorkQueueConflict
	}
	if result != expected {
		return domain.ErrWorkQueueConflict
	}
	return nil
}

// WorkflowRead keeps ownership, command receipts and task evidence in one
// SQLite snapshot without acquiring a task mutation lease.
func (s *Store) WorkflowRead(ctx context.Context, fn func(*gen.Queries) error) error {
	tx, err := s.readDB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return fn(s.qr.WithTx(tx))
}

// WorkflowMergeSetting reads the saved switch without evaluating readiness.
func (s *Store) WorkflowMergeSetting(ctx context.Context, root domain.SessionID) (bool, error) {
	if item, found, err := s.WorkQueueItemForSession(ctx, root); err != nil || found {
		return item.Settings.AutoMerge, err
	}
	row, err := s.qr.GetTaskAutoMerge(ctx, string(root))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return row.Enabled, err
}

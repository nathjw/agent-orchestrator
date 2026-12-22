// Package taskworkflow executes the task transition model. Storage owns atomic
// state and operation progress; adapters own input draining and external effects.
package taskworkflow

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskmutation"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
)

// Store persists lifecycle, intent and exact-generation stop receipts.
type Store interface {
	CheckWorkflowClosure(context.Context, domain.SessionID, string) error
	GetTaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, bool, error)
	GetTaskOperation(context.Context, string) (domain.TaskOperation, bool, error)
	GetTaskOperationByRequest(context.Context, string) (domain.TaskOperation, bool, error)
	BeginTaskOperation(context.Context, domain.SessionID, string, domain.TaskCommand, string, int64, time.Time) (domain.TaskOperation, bool, error)
	TaskOperationContext(context.Context, string) (context.Context, error)
	AdvanceTaskOperation(context.Context, string, int64, domain.TaskOperationPhase, string, time.Time) (domain.TaskOperation, error)
	ListTaskOperationMembers(context.Context, string) ([]domain.TaskStoppedMember, error)
	ConfirmTaskMemberStopped(context.Context, domain.TaskStoppedMember, int64) error
	CommitTaskOperation(context.Context, string, int64, time.Time) (domain.TaskWorkflow, error)
	ListActiveTaskOperations(context.Context) ([]domain.TaskOperation, error)
}

// Effects must not hold the storage mutation lock during external I/O.
// Prepare closes local admission and drains already-admitted operations before
// durable ownership is claimed. Explicit stop may cancel/drain admitted setup,
// whose own provisioning journal records rollback before task ownership begins.
// It must not stop established runtime resources. Its release is idempotent.
// For recovery, ctx already carries the recorded operation's authority.
type Effects interface {
	Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (release func(), err error)
	// StopMember confirms termination of the reserved resource identity and
	// records the exited activity fact. Unknown outcomes return an error, leaving
	// durable ownership in recovery_required. Retrying the same stop is safe.
	StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error
}

type cancelledLeadKey struct{}

// WithCancelledLeadReopen binds explicit recovery to a single cancelled lead.
// Ordinary runtime wakes and queue restoration must never opt in.
func WithCancelledLeadReopen(ctx context.Context, id domain.SessionID) context.Context {
	return context.WithValue(ctx, cancelledLeadKey{}, id)
}

// CancelledLeadReopen reports whether this request may release the lead.
func CancelledLeadReopen(ctx context.Context, id domain.SessionID) bool {
	return id != "" && ctx.Value(cancelledLeadKey{}) == id
}

// Request binds an explicit command to a task revision and retry identity.
type Request struct {
	TaskID           domain.SessionID
	RequestID        string
	Command          domain.TaskCommand
	Reason           string
	ExpectedRevision int64
}

// Engine executes the central lifecycle plan through durable operations.
type Engine struct {
	store   Store
	effects Effects
	clock   func() time.Time
	// This runner gate prevents duplicate effects in this daemon. It is distinct
	// from the storage gate: observations and cancellation do not acquire it.
	runners taskmutation.Gate
}

// New binds a workflow store and its runtime effects.
func New(store Store, effects Effects) *Engine {
	return &Engine{store: store, effects: effects, clock: func() time.Time { return time.Now().UTC() }}
}

// Run executes or retries one revision-checked task command.
func (e *Engine) Run(ctx context.Context, request Request) (domain.TaskWorkflow, error) {
	task, found, err := e.store.GetTaskWorkflow(ctx, request.TaskID)
	if err != nil {
		return task, err
	}
	if !found {
		return task, ports.ErrSessionNotFound
	}
	_, releaseRunner, err := e.runners.Acquire(ctx, task.TaskID)
	if err != nil {
		return task, err
	}
	defer releaseRunner()
	// Refresh after waiting for another command, before taking local leases.
	task, found, err = e.store.GetTaskWorkflow(ctx, task.TaskID)
	if err != nil {
		return task, err
	}
	if !found {
		return task, ports.ErrSessionNotFound
	}
	previous, exists, err := e.store.GetTaskOperationByRequest(ctx, request.RequestID)
	if err != nil {
		return task, err
	}
	// Preparation may cancel provisioning. A reused request ID must match its
	// original task and intent before any such external effect is allowed.
	if exists && (previous.TaskID != task.TaskID || previous.RequestHash != domain.TaskRequestHash(task.TaskID, request.Command, request.Reason, request.ExpectedRevision)) {
		return task, domain.ErrTaskRequestConflict
	}
	if exists && previous.Phase.Terminal() {
		// Validate the exact request without taking runtime admission leases again.
		op, _, err := e.store.BeginTaskOperation(ctx, task.TaskID, request.RequestID, request.Command, request.Reason, request.ExpectedRevision, e.clock())
		if err != nil {
			return task, err
		}
		return e.result(ctx, op)
	}
	if task.Operation != nil && task.Operation.RequestID != request.RequestID {
		return task, domain.ErrTaskOperationActive
	}
	// Reject stale intent before preparation can cancel admitted provisioning.
	if !exists && request.ExpectedRevision != task.Revision {
		return task, domain.ErrTaskChanged
	}
	if request.Command == domain.TaskComplete || request.Command == domain.TaskArchive {
		if err := e.store.CheckWorkflowClosure(ctx, task.TaskID, request.RequestID); err != nil {
			return task, err
		}
	}
	effectCtx := ctx
	if task.Operation != nil {
		effectCtx, err = e.store.TaskOperationContext(ctx, task.Operation.ID)
		if err != nil {
			return task, err
		}
	}
	if !exists && request.Command == domain.TaskComplete && request.Reason == "prs_settled" {
		check := workflow.Check{State: workflow.Ready, Reason: "prs_settled"}
		shadow.Compare(workflow.CompletionEvidence(task, check), "ao.requestCompletion", check)
	}
	release, err := e.effects.Prepare(effectCtx, task, request.Command)
	if err != nil {
		return task, err
	}
	defer release()
	op, _, err := e.store.BeginTaskOperation(ctx, task.TaskID, request.RequestID, request.Command, request.Reason, request.ExpectedRevision, e.clock())
	if err != nil {
		return task, err
	}
	if op.Phase.Terminal() {
		return e.result(ctx, op)
	}
	return e.runOwned(ctx, op)
}

// Resume uses recorded intent, never infers completion from an absent process.
// It is also the explicit retry path for recovery_required operations.
func (e *Engine) Resume(ctx context.Context, id string) (domain.TaskWorkflow, error) {
	op, found, err := e.store.GetTaskOperation(ctx, id)
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	if !found {
		return domain.TaskWorkflow{}, fmt.Errorf("task operation %s not found", id)
	}
	_, releaseRunner, err := e.runners.Acquire(ctx, op.TaskID)
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	defer releaseRunner()
	op, found, err = e.store.GetTaskOperation(ctx, id)
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	if !found {
		return domain.TaskWorkflow{}, fmt.Errorf("task operation %s not found", id)
	}
	if op.Phase.Terminal() {
		return e.result(ctx, op)
	}
	task, found, err := e.store.GetTaskWorkflow(ctx, op.TaskID)
	if err != nil {
		return task, err
	}
	if !found {
		return task, ports.ErrSessionNotFound
	}
	effectCtx, err := e.store.TaskOperationContext(ctx, op.ID)
	if err != nil {
		return task, err
	}
	release, err := e.effects.Prepare(effectCtx, task, op.Command)
	if err != nil {
		return task, err
	}
	defer release()
	return e.runOwned(ctx, op)
}

// Recover attempts each unfinished operation once. A failure remains visible
// with its ownership intact and does not prevent unrelated tasks recovering.
func (e *Engine) Recover(ctx context.Context) error {
	operations, err := e.store.ListActiveTaskOperations(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, op := range operations {
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		if _, err = e.Resume(ctx, op.ID); err != nil {
			failures = append(failures, fmt.Errorf("recover task %s operation %s: %w", op.TaskID, op.ID, err))
		}
	}
	return errors.Join(failures...)
}

func (e *Engine) runOwned(ctx context.Context, op domain.TaskOperation) (domain.TaskWorkflow, error) {
	ownerCtx, err := e.store.TaskOperationContext(ctx, op.ID)
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	advance := func(phase domain.TaskOperationPhase) error {
		next, err := e.store.AdvanceTaskOperation(ownerCtx, op.ID, op.Revision, phase, "", e.clock())
		if err == nil {
			op = next
		}
		return err
	}
	fail := func(cause error) (domain.TaskWorkflow, error) {
		phase := domain.TaskOperationFailed
		if op.Phase == domain.TaskOperationStopping || op.Phase == domain.TaskOperationCommitting || op.Phase == domain.TaskOperationRecovery {
			phase = domain.TaskOperationRecovery
		}
		// Persist uncertainty even when the caller's deadline expired. No effects
		// run in this bounded bookkeeping context.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ownerCtx), 5*time.Second)
		defer cancel()
		if op.Phase != phase {
			_, saveErr := e.store.AdvanceTaskOperation(saveCtx, op.ID, op.Revision, phase, cause.Error(), e.clock())
			cause = errors.Join(cause, saveErr)
		}
		task, _, readErr := e.store.GetTaskWorkflow(saveCtx, op.TaskID)
		return task, errors.Join(cause, readErr)
	}
	task, found, err := e.store.GetTaskWorkflow(ownerCtx, op.TaskID)
	if err != nil {
		return fail(err)
	}
	if !found {
		return fail(ports.ErrSessionNotFound)
	}
	transition, err := domain.PlanTaskTransition(task, op.Command)
	if err != nil {
		return fail(err)
	}
	if op.Phase == domain.TaskOperationRequested {
		if err = advance(domain.TaskOperationDraining); err != nil {
			return fail(err)
		}
	}
	if op.Phase == domain.TaskOperationDraining || op.Phase == domain.TaskOperationRecovery {
		next := domain.TaskOperationCommitting
		if transition.RequireStopped {
			next = domain.TaskOperationStopping
		}
		if err = advance(next); err != nil {
			return fail(err)
		}
	}
	if op.Phase == domain.TaskOperationStopping {
		members, err := e.store.ListTaskOperationMembers(ownerCtx, op.ID)
		if err != nil {
			return fail(err)
		}
		for _, member := range members {
			if member.Stopped {
				continue
			}
			if err = e.effects.StopMember(ownerCtx, op, member); err != nil {
				return fail(err)
			}
			if err = e.store.ConfirmTaskMemberStopped(ownerCtx, member, op.Revision); err != nil {
				return fail(err)
			}
		}
		if err = advance(domain.TaskOperationCommitting); err != nil {
			return fail(err)
		}
	}
	result, err := e.store.CommitTaskOperation(ownerCtx, op.ID, op.Revision, e.clock())
	if (op.Command == domain.TaskComplete || op.Command == domain.TaskArchive) && (errors.Is(err, domain.ErrTaskCostLimitReached) || errors.Is(err, domain.ErrTaskChanged)) {
		// The transaction can retire a stale closure after verifying
		// stop receipts. Preserve recovery ownership for any other failure.
		current, found, readErr := e.store.GetTaskOperation(ctx, op.ID)
		if readErr != nil || !found || !current.Phase.Terminal() {
			return fail(errors.Join(err, readErr))
		}
		task, _, readErr := e.store.GetTaskWorkflow(ctx, op.TaskID)
		return task, errors.Join(err, readErr)
	}
	if err != nil {
		return fail(err)
	}
	return result, nil
}

func (e *Engine) result(ctx context.Context, op domain.TaskOperation) (domain.TaskWorkflow, error) {
	task, found, err := e.store.GetTaskWorkflow(ctx, op.TaskID)
	if err != nil {
		return task, err
	}
	if !found {
		return task, ports.ErrSessionNotFound
	}
	if op.Phase != domain.TaskOperationSucceeded {
		return task, fmt.Errorf("task operation %s %s: %s", op.ID, op.Phase, op.Error)
	}
	return task, nil
}

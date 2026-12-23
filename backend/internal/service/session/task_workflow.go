package session

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// TaskWorkflow reads the root task state without starting execution.
func (s *Service) TaskWorkflow(ctx context.Context, id domain.SessionID) (domain.TaskWorkflow, error) {
	reader, ok := s.store.(interface {
		GetTaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, bool, error)
	})
	if !ok {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_WORKFLOW_UNAVAILABLE", "Task workflow is unavailable", nil)
	}
	task, found, err := reader.GetTaskWorkflow(ctx, id)
	if err != nil {
		return task, toAPIError(err)
	}
	if !found {
		return task, apierr.NotFound("TASK_NOT_FOUND", "Unknown worker task")
	}
	return task, nil
}

// ApplyTaskCommand delegates a revision-checked transition to the workflow.
func (s *Service) ApplyTaskCommand(ctx context.Context, req taskworkflow.Request) (domain.TaskWorkflow, error) {
	manager, ok := s.manager.(interface {
		ApplyTaskCommand(context.Context, taskworkflow.Request) (domain.TaskWorkflow, error)
	})
	if !ok {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_WORKFLOW_UNAVAILABLE", "Task workflow is unavailable", nil)
	}
	task, err := manager.ApplyTaskCommand(ctx, req)
	return task, toAPIError(err)
}

// RecoverTaskOperation resumes only an operation belonging to the requested task.
func (s *Service) RecoverTaskOperation(ctx context.Context, id domain.SessionID, operation string) (domain.TaskWorkflow, error) {
	task, err := s.TaskWorkflow(ctx, id)
	if err != nil {
		return task, err
	}
	reader, ok := s.store.(interface {
		GetTaskOperation(context.Context, string) (domain.TaskOperation, bool, error)
	})
	if !ok {
		return task, apierr.Conflict("TASK_WORKFLOW_UNAVAILABLE", "Task workflow is unavailable", nil)
	}
	op, found, err := reader.GetTaskOperation(ctx, operation)
	if err != nil {
		return task, toAPIError(err)
	}
	if !found || op.TaskID != task.TaskID {
		return task, apierr.Conflict("TASK_CHANGED", "The operation does not belong to this task", nil)
	}
	manager, ok := s.manager.(interface {
		ResumeTaskOperation(context.Context, string) (domain.TaskWorkflow, error)
	})
	if !ok {
		return task, apierr.Conflict("TASK_WORKFLOW_UNAVAILABLE", "Task workflow is unavailable", nil)
	}
	task, err = manager.ResumeTaskOperation(ctx, operation)
	return task, toAPIError(err)
}

// DeliverPlanningResult validates references on this host without accepting completion.
func (s *Service) DeliverPlanningResult(ctx context.Context, id domain.SessionID, input domain.PlanningDelivery) (domain.TaskWorkflow, error) {
	writer, ok := s.store.(interface {
		DeliverPlanningResult(context.Context, domain.SessionID, domain.PlanningDelivery) (domain.TaskWorkflow, error)
	})
	if !ok {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_WORKFLOW_UNAVAILABLE", "Planning delivery is unavailable", nil)
	}
	result, err := writer.DeliverPlanningResult(ctx, id, input)
	if errors.Is(err, ports.ErrSessionNotFound) {
		return result, apierr.NotFound("TASK_NOT_FOUND", "Unknown worker task")
	}
	return result, toAPIError(err)
}

// SwitchToImplementation changes the saved workflow without dispatching a turn.
func (s *Service) SwitchToImplementation(ctx context.Context, id domain.SessionID, revision int64) (domain.TaskWorkflow, error) {
	return s.SwitchWorkflow(ctx, id, revision, "")
}
func (s *Service) SwitchWorkflow(ctx context.Context, id domain.SessionID, revision int64, ref string) (domain.TaskWorkflow, error) {
	if err := domain.TaskImplementation.ValidateWorkflow(ref); err != nil {
		return domain.TaskWorkflow{}, err
	}
	writer, ok := s.store.(interface {
		SwitchWorkflow(context.Context, domain.SessionID, int64, string) error
	})
	if !ok {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_WORKFLOW_UNAVAILABLE", "Workflow changes are unavailable", nil)
	}
	err := writer.SwitchWorkflow(ctx, id, revision, ref)
	switch {
	case errors.Is(err, ports.ErrSessionNotFound):
		return domain.TaskWorkflow{}, apierr.NotFound("TASK_NOT_FOUND", "Unknown worker task")
	case errors.Is(err, domain.ErrWorkQueueConflict):
		return domain.TaskWorkflow{}, apierr.Conflict("WORK_QUEUE_CONFLICT", "Queue tasks keep the workflow chosen at admission", nil)
	case errors.Is(err, domain.ErrTaskUnsettled):
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_UNSETTLED", "Wait for all task agents to be idle and finish pending work before switching", nil)
	case err != nil:
		return domain.TaskWorkflow{}, toAPIError(err)
	}
	return s.TaskWorkflow(ctx, id)
}

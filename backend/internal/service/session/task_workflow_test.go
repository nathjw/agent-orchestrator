package session

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type workflowStore struct {
	*fakeStore
	task      domain.TaskWorkflow
	operation domain.TaskOperation
}

func (s *workflowStore) GetTaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, bool, error) {
	return s.task, true, nil
}
func (s *workflowStore) GetTaskOperation(context.Context, string) (domain.TaskOperation, bool, error) {
	return s.operation, true, nil
}

type workflowCommander struct {
	*fakeCommander
	resumed bool
	result  domain.TaskWorkflow
}

func (m *workflowCommander) ResumeTaskOperation(context.Context, string) (domain.TaskWorkflow, error) {
	m.resumed = true
	return m.result, nil
}

func TestTaskRecoveryRetriesFinishedOperationAndRejectsAnotherTask(t *testing.T) {
	task := domain.TaskWorkflow{TaskID: "task-1", Lifecycle: domain.TaskCompleted}
	store := &workflowStore{task: task, operation: domain.TaskOperation{ID: "operation", TaskID: task.TaskID, Phase: domain.TaskOperationSucceeded}}
	manager := &workflowCommander{result: task}
	service := &Service{store: store, manager: manager}
	result, err := service.RecoverTaskOperation(t.Context(), task.TaskID, "operation")
	if err != nil || !manager.resumed || result.Lifecycle != domain.TaskCompleted {
		t.Fatalf("finished retry: %+v %v", result, err)
	}
	manager.resumed = false
	store.operation.TaskID = "another-task"
	if _, err := service.RecoverTaskOperation(t.Context(), task.TaskID, "operation"); err == nil || manager.resumed {
		t.Fatalf("cross-task recovery admitted: %v", err)
	}
}

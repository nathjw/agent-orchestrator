package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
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

func TestPlanningDeliveryMissingTaskReturnsNotFound(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	svc := NewWithDeps(Deps{Store: st})
	input := domain.PlanningDelivery{RequestID: "delivery", ExpectedRevision: 1, Summary: "Plan ready", References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}}}
	for _, scenario := range []string{"unknown", "deleted after read"} {
		t.Run(scenario, func(t *testing.T) {
			id := domain.SessionID("missing")
			if scenario == "deleted after read" {
				rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPlanning, CreatedAt: time.Now(), UpdatedAt: time.Now()})
				if err != nil {
					t.Fatal(err)
				}
				id = rec.ID
				workflow, err := svc.TaskWorkflow(t.Context(), id)
				if err != nil {
					t.Fatal(err)
				}
				input.ExpectedRevision = workflow.Revision
				if deleted, err := st.DeleteSession(t.Context(), id); err != nil || !deleted {
					t.Fatalf("delete: %v %v", deleted, err)
				}
			}
			_, err := svc.DeliverPlanningResult(t.Context(), id, input)
			var apiError *apierr.Error
			if !errors.As(err, &apiError) || apiError.Kind != apierr.KindNotFound || apiError.Code != "TASK_NOT_FOUND" {
				t.Fatalf("want classified 404, got %v", err)
			}
		})
	}
}

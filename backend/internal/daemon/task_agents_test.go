package daemon

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestShellInputUsesRootTaskExecutionFence(t *testing.T) {
	locator := &sessionWorkspaceLocator{}
	for name, record := range map[string]domain.SessionRecord{
		"completed root":   {Kind: domain.KindWorker, TaskLifecycle: domain.TaskCompleted},
		"archived root":    {Kind: domain.KindWorker, TaskLifecycle: domain.TaskArchived},
		"owned transition": {Kind: domain.KindWorker, TaskLifecycle: domain.TaskOpen, TaskOperationID: "stop"},
		"locked child":     {Kind: domain.KindWorker, TaskParentID: "root", TaskAgentLocked: true},
	} {
		t.Run(name, func(t *testing.T) {
			if err := locator.taskAgentShellInput(t.Context(), domain.Session{SessionRecord: record}); err == nil {
				t.Fatal("shell execution bypassed task fence")
			}
		})
	}
	if err := locator.taskAgentShellInput(t.Context(), domain.Session{SessionRecord: domain.SessionRecord{Kind: domain.KindWorker, TaskLifecycle: domain.TaskOpen}}); err != nil {
		t.Fatal(err)
	}
}

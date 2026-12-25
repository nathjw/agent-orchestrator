package session

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func killedProcessError(t *testing.T) error {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX signal semantics")
	}
	err := exec.Command("sh", "-c", "kill -9 $$").Run()
	if err == nil || err.Error() != "signal: killed" {
		t.Fatalf("killed process error = %v, want signal: killed", err)
	}
	return err
}

// A git or agent process killed by the spawn's expired deadline returns its
// own error, not context.DeadlineExceeded; under an expired context both are
// timeouts, and without one they keep their stage's code.
func TestKilledStagesUnderAnExpiredBudgetAreSpawnTimeouts(t *testing.T) {
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	stages := map[string]error{
		"git worktree killed": fmt.Errorf("spawn w-1: %w: git worktree add: %w", sessionmanager.ErrWorkspaceCreate, killedProcessError(t)),
		"ACP peer disconnected": fmt.Errorf("spawn w-1: %w: initialize: %w", sessionmanager.ErrChatController,
			errors.New(`request failed: {"error":"peer disconnected before response"}`)),
	}
	wantLive := map[string]string{"git worktree killed": "WORKSPACE_CREATE_FAILED", "ACP peer disconnected": "CHAT_CONTROLLER_FAILED"}
	for name, stageErr := range stages {
		relabelled := sessionmanager.RelabelSpawnTimeout(stageErr, expired)
		var apiErr *apierr.Error
		if !errors.As(toSpawnAPIError(relabelled), &apiErr) || apiErr.Code != "SPAWN_TIMEOUT" {
			t.Errorf("%s under an expired budget = %v, want SPAWN_TIMEOUT", name, toSpawnAPIError(relabelled))
		}
		live := sessionmanager.RelabelSpawnTimeout(stageErr, context.Background())
		if !errors.As(toSpawnAPIError(live), &apiErr) || apiErr.Code != wantLive[name] {
			t.Errorf("%s with a live budget = %v, want %s", name, toSpawnAPIError(live), wantLive[name])
		}
	}
}

func TestCancelledSpawnReturnsCancellationCode(t *testing.T) {
	st := newFakeStore()
	st.projects["mer"] = domain.ProjectRecord{ID: "mer"}
	svc := NewWithDeps(Deps{Manager: &fakeCommander{spawnErr: fmt.Errorf("spawn: %w", context.Canceled)}, Store: st})
	_, _, _, err := svc.Spawn(context.Background(), ports.SpawnConfig{ProjectID: "mer"})
	var apiError *apierr.Error
	if !errors.As(err, &apiError) || apiError.Code != "SPAWN_CANCELLED" {
		t.Fatalf("error = %v, want SPAWN_CANCELLED", err)
	}
}

func TestWorkflowUnavailableBeforeSpawn(t *testing.T) {
	cause := flow.AgentUnavailable{Workflow: "team.build@1", Agent: "analyst", Cause: flow.ErrReviewerUnavailable}
	var refusal *apierr.Error
	if !errors.As(toSpawnAPIError(fmt.Errorf("spawn: %w", cause)), &refusal) || refusal.Kind != apierr.KindConflict || refusal.Code != "WORKFLOW_AGENT_UNAVAILABLE" {
		t.Fatalf("expected a definitive workflow refusal, got %v", refusal)
	}
}

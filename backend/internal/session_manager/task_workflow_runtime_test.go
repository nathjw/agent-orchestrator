package sessionmanager

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestTaskStopRetainsTerminalIdentityUntilReceipt(t *testing.T) {
	m, store, runtime, _ := taskAgentLifecycleFixture(t)
	rec := store.sessions["mer-main"]
	rec.Mode = domain.SessionModeTUI
	rec.Harness = domain.HarnessCodex
	rec.TaskLifecycle = domain.TaskOpen
	rec.Activity.State = domain.ActivityIdle
	rec.Metadata.RuntimeHandleID = "terminal-main"
	rec.Metadata.RuntimeLaunchID = "launch-main"
	store.sessions[rec.ID] = rec
	member := domain.TaskStoppedMember{SessionID: rec.ID, RuntimeLaunchID: rec.Metadata.RuntimeLaunchID}
	effect := taskWorkflowEffects{m}
	// Simulate losing the receipt after a successful external stop and session
	// projection. Recovery must still be able to target that exact terminal.
	for range 2 {
		if err := effect.StopMember(t.Context(), domain.TaskOperation{}, member); err != nil {
			t.Fatal(err)
		}
		if got := store.sessions[rec.ID]; got.Metadata.RuntimeHandleID != "terminal-main" || got.Activity.State != domain.ActivityExited {
			t.Fatalf("lost retry identity: %+v", got)
		}
	}
	if runtime.destroyed != 2 {
		t.Fatalf("stop retries = %d, want 2", runtime.destroyed)
	}
}

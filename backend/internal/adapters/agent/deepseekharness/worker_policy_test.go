package deepseekharness

import (
	"os/exec"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestWorkerSandboxMode(t *testing.T) {
	for mode, want := range map[ports.PermissionMode]string{ports.PermissionModeDefault: "", ports.PermissionModeAuto: "workspace-write", ports.PermissionModeAcceptEdits: "workspace-write", ports.PermissionModeBypassPermissions: "danger-full-access"} {
		if got := WorkerSandboxMode(mode); got != want {
			t.Errorf("%s: got %s want %s", mode, got, want)
		}
	}
}
func TestWorkerPolicyTurnBoundary(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is required for native policy tests")
	}
	if output, err := exec.CommandContext(t.Context(), node, "--test", "worker_policy_test.mjs").CombinedOutput(); err != nil {
		t.Fatalf("policy hooks: %v\n%s", err, output)
	}
}

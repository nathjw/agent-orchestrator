package deepseekharnessacp

import (
	"os/exec"
	"testing"
)

func TestNativeWorkerACPBridge(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required for DSH worker ACP bridge tests")
	}
	cmd := exec.CommandContext(t.Context(), node, "worker_acp_test.mjs")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("worker ACP bridge: %v\n%s", err, out)
	}
}

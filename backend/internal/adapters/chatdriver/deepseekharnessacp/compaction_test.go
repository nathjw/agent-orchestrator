package deepseekharnessacp

import (
	"os/exec"
	"testing"
)

func TestNativeCompactionBridge(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required for DSH compaction bridge tests")
	}
	cmd := exec.CommandContext(t.Context(), node, "--test", "compaction_test.mjs")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("compaction bridge: %v\n%s", err, out)
	}
}

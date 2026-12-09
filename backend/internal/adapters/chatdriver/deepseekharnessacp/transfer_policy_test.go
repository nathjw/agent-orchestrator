package deepseekharnessacp

import (
	"os/exec"
	"testing"
)

func TestStrictTransferRequestGuard(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node required for installed DSH guard tests")
	}
	cmd := exec.CommandContext(t.Context(), node, "--test", "transfer_policy_test.mjs")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("request guard: %v\n%s", err, output)
	}
}

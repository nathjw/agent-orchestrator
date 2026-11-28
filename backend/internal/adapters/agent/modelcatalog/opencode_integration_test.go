package modelcatalog

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// resolveRealOpenCode finds an opencode binary the way the daemon would, so the
// integration tests run the user's actual CLI. It skips (never fails) when no
// opencode is installed, keeping CI green on machines without it.
func resolveRealOpenCode(t *testing.T) string {
	t.Helper()
	if path, err := exec.LookPath("opencode"); err == nil && path != "" {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		candidate := filepath.Join(home, ".opencode", "bin", "opencode")
		if info, err := os.Stat(candidate); err == nil && info.Mode()&0o111 != 0 {
			return candidate
		}
	}
	t.Skip("opencode binary not installed; skipping live discovery integration test")
	return ""
}

// TestOpenCodeDiscoveryRunsAgainstRealBinary is the regression guard for the
// "Unrecognized flag: --pure" failure: it runs the exact command the daemon
// builds against the installed opencode and asserts a non-empty catalog.
func TestOpenCodeDiscoveryRunsAgainstRealBinary(t *testing.T) {
	binary := resolveRealOpenCode(t)
	catalog, err := (Discoverer{}).Discover(context.Background(), ports.AgentModelDiscoveryRequest{
		AgentID: "opencode",
		Binary:  binary,
	})
	if err != nil {
		t.Fatalf("live opencode discovery failed: %v", err)
	}
	if len(catalog.Models) == 0 {
		t.Fatalf("live opencode discovery returned no models")
	}
}

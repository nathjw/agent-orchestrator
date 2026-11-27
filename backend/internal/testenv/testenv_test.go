package testenv

import (
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
)

func TestClearSessionRemovesParentConnectionAndPreservesFixtureMarkers(t *testing.T) {
	keys := append([]string{"AO_SESSION_ID", "AO_PROJECT_ID", "AO_DATA_DIR", "AO_RUN_FILE"}, agentcli.EnvKeys...)
	for _, key := range keys {
		t.Setenv(key, "parent-session-value")
	}
	t.Setenv("AO_E2E_TEST_BINARY", "/fixture/test-binary")
	t.Setenv("AO_E2E_FAKE_APPROVAL_ACP", "1")

	ClearSession()

	for _, key := range keys {
		if _, exists := os.LookupEnv(key); exists {
			t.Errorf("parent connection variable %s is still set", key)
		}
	}
	if got := os.Getenv("AO_E2E_TEST_BINARY"); got != "/fixture/test-binary" {
		t.Errorf("fixture binary = %q, want /fixture/test-binary", got)
	}
	if got := os.Getenv("AO_E2E_FAKE_APPROVAL_ACP"); got != "1" {
		t.Errorf("fake provider marker = %q, want 1", got)
	}
}

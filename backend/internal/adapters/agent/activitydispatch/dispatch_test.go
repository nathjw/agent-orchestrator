package activitydispatch

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Every callback token must belong to the selectable harness catalog.
func TestDeriverTokensAreKnownHarnesses(t *testing.T) {
	for token := range Derivers {
		if !domain.AgentHarness(token).IsKnown() {
			t.Errorf("deriver token %q is not a known AgentHarness", token)
		}
	}
}

func TestSupportsHarness(t *testing.T) {
	for _, h := range []domain.AgentHarness{domain.HarnessCodex, domain.HarnessClaudeCode, domain.HarnessOpenCode, domain.HarnessOpenCodeV2, domain.HarnessDeepSeek} {
		if !SupportsHarness(h) {
			t.Errorf("SupportsHarness(%q) = false, want true", h)
		}
	}
	// Harnesses with no callback pipeline must read as unsupported.
	for _, h := range []domain.AgentHarness{domain.AgentHarness("unsupported"), domain.AgentHarness("")} {
		if SupportsHarness(h) {
			t.Errorf("SupportsHarness(%q) = true, want false", h)
		}
	}
}

func TestOpenCodeV2DispatchesManagedPluginActivity(t *testing.T) {
	got, ok := Derive("opencode-v2", "permission-blocked", []byte(`{"session_id":"ses_v2"}`))
	if !ok || got != domain.ActivityBlocked {
		t.Fatalf("Derive(opencode-v2, permission-blocked) = (%q, %v), want (%q, true)", got, ok, domain.ActivityBlocked)
	}
}

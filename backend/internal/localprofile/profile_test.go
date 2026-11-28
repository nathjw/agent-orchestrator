package localprofile_test

import (
	"testing"

	agentregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/registry"
	chatregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

func TestLocalProfileKeepsApprovedRemoteAgentDrivers(t *testing.T) {
	if !localprofile.Enabled {
		t.Fatal("private profile was not compiled in")
	}
	agents, err := agentregistry.Build()
	if err != nil {
		t.Fatal(err)
	}
	chat := chatregistry.Build(nil, nil)
	for _, harness := range domain.AllHarnesses {
		if _, ok := agents.Get(string(harness)); !ok {
			t.Errorf("approved harness %s must remain usable", harness)
		}
		wantChat := harness != domain.HarnessGemini
		if chat.SupportsChat(harness) != wantChat {
			t.Errorf("chat support for %s = %v, want %v", harness, !wantChat, wantChat)
		}
	}
}

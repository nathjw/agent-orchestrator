package registry_test

import (
	"testing"

	agentregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/registry"
	chatregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestApprovedRemoteAgentDrivers(t *testing.T) {
	agents, err := agentregistry.Build()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(agentregistry.Harnessed()), len(domain.AllHarnesses); got != want {
		t.Fatalf("registered %d drivers, want %d", got, want)
	}
	chat := chatregistry.Build(nil, nil)
	for _, harness := range domain.AllHarnesses {
		if _, ok := agents.Get(string(harness)); !ok {
			t.Errorf("approved harness %s must remain usable", harness)
		}
		if !chat.SupportsChat(harness) {
			t.Errorf("missing chat support for %s", harness)
		}
	}
}

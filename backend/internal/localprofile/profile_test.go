//go:build ao_local

package localprofile_test

import (
	"testing"

	agentregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/registry"
	chatregistry "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/registry"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

func TestLocalProfileExcludesUnrealButKeepsRemoteAgentDrivers(t *testing.T) {
	if !localprofile.Enabled {
		t.Fatal("private profile was not compiled in")
	}
	agents, err := agentregistry.Build()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := agents.Get("unreal-agent"); ok {
		t.Fatal("embedded Unreal execution remains registered")
	}
	chat := chatregistry.Build(nil, nil)
	if chat.SupportsChat(domain.HarnessUnreal) {
		t.Fatal("embedded Unreal chat remains registered")
	}
	if _, ok := agents.Get("opencode-v2"); !ok || !chat.SupportsChat(domain.HarnessOpenCodeV2) {
		t.Fatal("the configured local OpenCode harness must remain usable")
	}
}

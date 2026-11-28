package sessionmanager

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (m *Manager) terminalVersionRefreshSupported(harness domain.AgentHarness) bool {
	agent, ok := m.agents.Agent(harness)
	if !ok {
		return false
	}
	capability, ok := agent.(ports.AgentTerminalVersionRefresher)
	return ok && capability.SupportsTerminalVersionRefresh()
}

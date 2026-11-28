package sessionmanager

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (m *Manager) exactTerminalResumeSupported(harness domain.AgentHarness) bool {
	agent, ok := m.agents.Agent(harness)
	if !ok {
		return false
	}
	capability, ok := agent.(ports.AgentExactTerminalResumer)
	return ok && capability.SupportsExactTerminalResume()
}

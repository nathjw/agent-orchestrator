package daemon

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
)

// Applied after config loading to disable capabilities excluded from the private artifact.
func applyLocalProfile(cfg *config.Config) {
	cfg.UpdateWhileRunning = false
	cfg.UpdateWhenIdle = false
	cfg.AgentBrowserURL = ""
	cfg.AgentBrowserToken = ""
}

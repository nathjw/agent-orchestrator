package daemon

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
)

// Applied after config loading to disable capabilities excluded from the private artifact.
func applyLocalProfile(cfg *config.Config) {
	cfg.HarnessUpdateChecks = false
	cfg.UpdateWhileRunning = false
	cfg.UpdateWhenIdle = false
	cfg.VersionRefresh = false
	cfg.TUIVersionRefresh = false
	cfg.AgentBrowserURL = ""
	cfg.AgentBrowserToken = ""
}

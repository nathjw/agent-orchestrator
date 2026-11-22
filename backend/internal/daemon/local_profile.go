package daemon

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

// Applied after config loading: neither a legacy config nor inherited telemetry
// credentials may restore capabilities excluded from the private artifact.
func applyLocalProfile(cfg *config.Config) {
	if !localprofile.Enabled {
		return
	}
	cfg.Telemetry = config.TelemetryConfig{Remote: config.TelemetryRemoteOff}
	cfg.CloudOffering = false
	cfg.CloudControlPlaneURL = ""
	cfg.HarnessUpdateChecks = false
	cfg.UpdateWhileRunning = false
	cfg.UpdateWhenIdle = false
	cfg.VersionRefresh = false
	cfg.TUIVersionRefresh = false
	cfg.AgentBrowserURL = ""
	cfg.AgentBrowserToken = ""
}

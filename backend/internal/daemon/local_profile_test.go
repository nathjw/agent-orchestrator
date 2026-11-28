package daemon

import (
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
)

func TestLocalProfileOverridesLegacyConfiguration(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), Port: 3001, CloudOffering: true, CloudControlPlaneURL: "https://cloud.example",
		HarnessUpdateChecks: true, UpdateWhenIdle: true, UpdateWhileRunning: true, VersionRefresh: true, TUIVersionRefresh: true,
		AgentBrowserURL: "http://127.0.0.1:9222", AgentBrowserToken: "legacy"}

	applyLocalProfile(&cfg)
	if cfg.CloudOffering || cfg.CloudControlPlaneURL != "" || cfg.HarnessUpdateChecks || cfg.UpdateWhenIdle || cfg.UpdateWhileRunning || cfg.VersionRefresh || cfg.TUIVersionRefresh || cfg.AgentBrowserURL != "" || cfg.AgentBrowserToken != "" {
		t.Fatal("excluded capability survived")
	}
	if cfg.Port != 3001 || cfg.DataDir == "" {
		t.Fatal("host configuration was lost")
	}
	entries, err := os.ReadDir(cfg.DataDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("configuration created local state: %v, %v", entries, err)
	}
}

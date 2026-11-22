//go:build ao_local

package daemon

import (
	"log/slog"
	"os"
	"testing"

	telemetryadapter "github.com/aoagents/agent-orchestrator/backend/internal/adapters/telemetry"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
)

func TestLocalProfileOverridesLegacyConfigurationAndTelemetryCredentials(t *testing.T) {
	cfg := config.Config{DataDir: t.TempDir(), Port: 3001, CloudOffering: true, CloudControlPlaneURL: "https://cloud.example",
		HarnessUpdateChecks: true, UpdateWhenIdle: true, UpdateWhileRunning: true, VersionRefresh: true, TUIVersionRefresh: true,
		AgentBrowserURL: "http://127.0.0.1:9222", AgentBrowserToken: "legacy",
		Telemetry: config.TelemetryConfig{Events: true, Metrics: true, Remote: config.TelemetryRemotePostHog, PostHogKey: "legacy", SentryDSN: "https://key@example.com/1"}}
	// Even an unfiltered caller cannot initialize an exporter or install ID.
	sink, identity, active := newTelemetrySink(cfg, nil, slog.Default())
	if _, noop := sink.(telemetryadapter.NoopSink); !noop || identity != nil || active {
		t.Fatalf("telemetry initialized: %T, %v, %v", sink, identity, active)
	}
	applyLocalProfile(&cfg)
	if cfg.Telemetry.Events || cfg.Telemetry.Metrics || cfg.Telemetry.PostHogKey != "" || cfg.Telemetry.SentryDSN != "" || cfg.Telemetry.Remote != config.TelemetryRemoteOff {
		t.Fatal("legacy telemetry settings survived")
	}
	if cfg.CloudOffering || cfg.CloudControlPlaneURL != "" || cfg.HarnessUpdateChecks || cfg.UpdateWhenIdle || cfg.UpdateWhileRunning || cfg.VersionRefresh || cfg.TUIVersionRefresh || cfg.AgentBrowserURL != "" || cfg.AgentBrowserToken != "" {
		t.Fatal("excluded capability survived")
	}
	if cfg.Port != 3001 || cfg.DataDir == "" {
		t.Fatal("host configuration was lost")
	}
	entries, err := os.ReadDir(cfg.DataDir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("telemetry created local identity/state: %v, %v", entries, err)
	}
}

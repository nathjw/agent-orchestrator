package daemon

import (
	"context"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/systeminstall"
)

// runHarnessMaintenance retries interrupted installer restarts and removes
// installed releases once no running session needs them.
func runHarnessMaintenance(ctx context.Context, sessions sessionLifecycle, installs *systeminstall.Service, log *slog.Logger) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if err := sessions.RetryVersionMoves(ctx); err != nil && ctx.Err() == nil {
			log.Warn("resuming sessions after a failed harness restart failed", "err", err)
		}
		if installs != nil {
			installs.RunDeferredCleanups(ctx)
			installs.RemoveUnusedManagedReleases(ctx)
		}
	}
}

// managedHarnessRoot is where AO keeps versioned harness installs: under the
// AO data dir, like every other piece of AO state.
func managedHarnessRoot(cfg config.Config) string {
	if !cfg.ManagedHarnessInstalls || cfg.DataDir == "" {
		return ""
	}
	return filepath.Join(cfg.DataDir, "harnesses")
}

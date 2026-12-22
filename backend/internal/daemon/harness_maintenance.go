package daemon

import (
	"context"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/service/systeminstall"
)

// runHarnessMaintenance removes installed releases once no running session needs them.
func runHarnessMaintenance(ctx context.Context, installs *systeminstall.Service) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if installs != nil {
			installs.RemoveUnusedManagedReleases(ctx)
		}
	}
}

package daemon

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
)

// restoreMobileOnBoot restores the authenticated remote listener and wake
// ownership from persisted settings. The listener may select an available port
// when its previous port is occupied. Wake ownership is restored independently.
func restoreMobileOnBoot(path string, bs *controllers.BridgeService) error {
	if err := os.Remove(filepath.Join(filepath.Dir(path), "push-devices.json")); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("purge retired push registrations: %w", err)
	}
	state, err := mobilebridge.Load(path)
	if err != nil {
		return fmt.Errorf("load mobile bridge state: %w", err)
	}
	// Rewrite existing state once at startup to discard retired fields and credentials.
	if _, err := os.Stat(path); err == nil {
		if err := mobilebridge.Save(path, state); err != nil {
			return fmt.Errorf("purge retired mobile bridge state: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat mobile bridge state: %w", err)
	}
	if !state.Enabled && !state.KeepAwake {
		return nil
	}
	if err := bs.RestoreOnBoot(state); err != nil {
		return fmt.Errorf("restore mobile and awake settings: %w", err)
	}
	return nil
}

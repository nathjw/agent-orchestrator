package daemon

import (
	"fmt"
	"os"
	"path/filepath"
)

// purgeRetiredState runs under the daemon's data-directory lock before services
// start. Rooted removal cannot follow a parent symlink outside AO-owned state.
func purgeRetiredState(dataDir string) error {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return fmt.Errorf("open retired-state purge root: %w", err)
	}
	defer root.Close()
	path := filepath.Join("harnesses", "claude-code", "oauth-token")
	if err := root.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("purge retired Claude Cloud credential: %w", err)
	}
	return nil
}

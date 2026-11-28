package daemon

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// purgeRetiredState runs under the daemon's data-directory lock before services
// start. Rooted removal cannot follow a parent symlink outside AO-owned state.
func purgeRetiredState(dataDir string) (result error) {
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return fmt.Errorf("open retired-state purge root: %w", err)
	}
	defer func() { result = errors.Join(result, root.Close()) }()
	paths := []string{
		filepath.Join("harnesses", "claude-code", "oauth-token"),
		"github-pat.json",
		"cloud-auth.bin",
		"cloud-session.json",
		"cloud-agent-browser.key",
		"share-links.json",
		"session-share-links.bin",
		filepath.Join("mobile", "host.key"),
		filepath.Join("mobile", "host.key.bad"),
		filepath.Join("mobile", "named-tunnel.json"),
		"telemetry_opt_out",
		"telemetry_install_id",
		"telemetry_anonymous_id",
		"telemetry_installed_emitted",
		"telemetry_bound_user",
		"telemetry_experiment_cohort",
		"telemetry_cli_detected_emitted",
	}
	// The removed milestone writer used telemetry_first_<name> at the root.
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return fmt.Errorf("list retired telemetry markers: %w", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "telemetry_first_") {
			paths = append(paths, entry.Name())
		}
	}
	for _, path := range paths {
		if err := root.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("purge retired state %s: %w", path, err)
		}
	}
	// Only the removed historical switch reader used this directory.
	if err := root.RemoveAll("handoffs"); err != nil {
		return fmt.Errorf("purge retired switch handoffs: %w", err)
	}
	// The removed pricing refresher exclusively owned this versioned cache.
	if err := root.RemoveAll(filepath.Join("pricing", "catalog", "v1")); err != nil {
		return fmt.Errorf("purge retired pricing cache: %w", err)
	}
	// The removed review gateway owned per-reviewer directories. The retained
	// launcher still owns reviewer-runtime/bin, which must survive.
	reviewEntries, err := fs.ReadDir(root.FS(), "reviewer-runtime")
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("list retired reviewer state: %w", err)
	}
	for _, entry := range reviewEntries {
		if entry.Name() == "bin" {
			continue
		}
		if err := root.RemoveAll(filepath.Join("reviewer-runtime", entry.Name())); err != nil {
			return fmt.Errorf("purge retired reviewer state: %w", err)
		}
	}
	return nil
}

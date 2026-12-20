//go:build windows

package daemon

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/privatestate"
)

func prepareLocalStateDirectory(path string) error {
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) || filepath.Dir(path) == path || filepath.VolumeName(path) == path {
		return errors.New("local daemon requires a dedicated absolute state directory")
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	return privatestate.ProtectDirectory(path)
}

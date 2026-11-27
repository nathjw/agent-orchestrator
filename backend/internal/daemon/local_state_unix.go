//go:build !windows

package daemon

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

// ASB can create the data root with a group-writable umask. Codex correctly
// refuses credential stores beneath that ancestor. Tighten only AO's own state
// root, through a verified directory handle; do not relax the credential checks
// or change repository/parent permissions.
func prepareLocalStateDirectory(path string) error {
	if !localprofile.Enabled {
		return nil
	}
	if !filepath.IsAbs(path) || filepath.Dir(path) == path {
		return errors.New("local daemon requires a dedicated absolute state directory")
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(fd) }()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil {
		return err
	}
	if info.Uid != uint32(os.Geteuid()) { //nolint:gosec // G115: Geteuid returns a Unix uid_t; this restores its uint32 representation.
		return errors.New("local daemon state directory belongs to another user")
	}
	return unix.Fchmod(fd, 0o700)
}

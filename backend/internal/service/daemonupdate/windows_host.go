package daemonupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/mod/semver"

	"github.com/aoagents/agent-orchestrator/backend/internal/process"
)

// Windows shares release discovery and staging with systemd. The installed
// PowerShell worker runs independently of the daemon it replaces.
type windowsHost struct {
	bare
	helperHash string
	done       chan struct{}
}

func detectWindows(c *Config, dataDir, runFile, exe string) {
	home, err := os.UserHomeDir()
	root := filepath.Join(home, ".ao", "local-host")
	resources := filepath.Join(root, "current", "resources")
	install := filepath.Join(resources, "install")
	if err != nil || os.Getenv("AO_DAEMON_UPDATE_MODE") != Windows ||
		!strings.EqualFold(dataDir, filepath.Join(root, "data")) ||
		!strings.EqualFold(runFile, filepath.Join(root, "running.json")) ||
		!strings.EqualFold(exe, filepath.Join(resources, "daemon", "ao.exe")) {
		return
	}
	if _, err := os.Lstat(filepath.Join(root, "foreground")); !errors.Is(err, os.ErrNotExist) {
		return
	}
	for _, path := range []string{filepath.Dir(root), root, dataDir, filepath.Dir(resources),
		resources, filepath.Dir(exe), install, exe, filepath.Join(root, "ao.cmd"),
		filepath.Join(resources, "local-install.json"), filepath.Join(install, "install-daemon.ps1")} {
		if info, err := os.Lstat(path); err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
			return
		}
	}
	var receipt struct {
		ManagedBy, Tag, SourceCommit, Compatibility, Access      string
		BundleSHA256, DaemonSHA256, HelperSHA256, LauncherSHA256 string
	}
	if !readJSON(filepath.Join(resources, "local-install.json"), &receipt) ||
		receipt.ManagedBy != "release" || receipt.Tag != c.Installed.Tag ||
		receipt.SourceCommit != c.Installed.Commit || receipt.Compatibility != c.Installed.Schema ||
		(receipt.Access != "public" && receipt.Access != "gh") || !digestPattern.MatchString(receipt.BundleSHA256) ||
		!matchesDigest(exe, receipt.DaemonSHA256) || !matchesDigest(filepath.Join(root, "ao.cmd"), receipt.LauncherSHA256) ||
		!matchesDigest(filepath.Join(install, "install-daemon.ps1"), receipt.HelperSHA256) {
		return
	}
	c.Installed.SHA256 = receipt.BundleSHA256
	c.Mode = Windows
	c.Installer = &windowsHost{
		bare:       bare{root: root, install: install, current: c.Installed, fetch: github(receipt.Access == "public")},
		helperHash: receipt.HelperSHA256,
	}
}

func (w *windowsHost) args(o Offer, tx string) ([]string, error) {
	helper := filepath.Join(w.install, "install-daemon.ps1")
	if len(tx) != 36 || uuid.Validate(tx) != nil || !stable(o.Tag) || semver.Compare(o.Tag, w.current.Tag) <= 0 ||
		!digestPattern.MatchString(o.SHA256) || !commitPattern.MatchString(o.Commit) ||
		!schemaPattern.MatchString(o.Schema) || !matchesDigest(helper, w.helperHash) {
		return nil, ErrInvalid
	}
	return []string{"-NoProfile", "-NonInteractive", "-File", helper,
		"-Transaction", tx, "-FromTag", w.current.Tag, "-DaemonPID", strconv.Itoa(os.Getpid()),
		"-ExpectedTag", o.Tag, "-ExpectedSHA256", o.SHA256, "-ExpectedCommit", o.Commit, "-ExpectedSchema", o.Schema}, nil
}

func (w *windowsHost) Stage(ctx context.Context, o Offer, tx string) error {
	args, err := w.args(o, tx)
	if err != nil {
		return err
	}
	if err := w.download(ctx, o, tx); err != nil {
		return err
	}
	return process.CommandContext(ctx, "pwsh.exe", append(args, "-VerifyOnly")...).Run()
}

func (w *windowsHost) Submit(ctx context.Context, o Offer, tx string) error {
	args, err := w.args(o, tx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// No CommandContext here. Shutdown cancels the parent context, but
	// verification and any rollback still belong to this worker.
	cmd := process.Command("pwsh.exe", args...)
	cmd.Dir = w.root
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	w.done = done
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return nil
}

func (w *windowsHost) Result(_ context.Context, o Offer, tx string) string {
	// Before shutdown the child may still be acquiring its exclusive file
	// handle. After restart that handle fences both readiness and rollback.
	if w.done != nil {
		select {
		case <-w.done:
		default:
			return ""
		}
	}
	lock, err := os.OpenFile(filepath.Join(w.root, ".deploy.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return ""
	}
	defer lock.Close()
	return w.result(o, tx)
}

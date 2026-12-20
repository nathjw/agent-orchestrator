package daemonupdate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestWindowsReleaseOwnership(t *testing.T) {
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("AO_DAEMON_UPDATE_MODE", Windows)
	root := filepath.Join(home, ".ao", "local-host")
	data, run := filepath.Join(root, "data"), filepath.Join(root, "running.json")
	resources := filepath.Join(root, "current", "resources")
	exe := filepath.Join(resources, "daemon", "ao.exe")
	helper := filepath.Join(resources, "install", "install-daemon.ps1")
	launcher := filepath.Join(root, "ao.cmd")
	require.NoError(t, os.MkdirAll(data, 0700))
	write := func(path, content string) string {
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, []byte(content), 0600))
		return fmt.Sprintf("%x", sha256.Sum256([]byte(content)))
	}
	feed := testFeed("v1.0.0")
	require.Equal(t, "ao-daemon-windows.json", feedName)
	require.Equal(t, "ao-daemon-v1.0.0-windows-x64.tar.gz", feed.Targets[0].Archive)
	write(filepath.Join(resources, "BUILD_INFO.json"), fmt.Sprintf(
		`{"formatVersion":1,"tag":"v1.0.0","version":"1.0.0","target":"daemon-windows-x64","sourceCommit":%q,"schemaCompatibility":%q}`,
		feed.SourceCommit, feed.SchemaCompatibility))
	receipt := map[string]string{
		"managedBy": "release", "access": "public", "tag": feed.Tag, "sourceCommit": feed.SourceCommit,
		"compatibility": feed.SchemaCompatibility, "bundleSHA256": feed.Targets[0].SHA256,
		"daemonSHA256": write(exe, "daemon"), "launcherSHA256": write(launcher, "launcher"),
		"helperSHA256": write(helper, "helper"),
	}
	detect := func() Config {
		c := Config{Mode: Pinned}
		detectAt(t.Context(), &c, feed.Version, feed.SourceCommit, data, run, exe)
		return c
	}
	require.Equal(t, Pinned, detect().Mode)
	save := func() {
		buf, err := json.Marshal(receipt)
		require.NoError(t, err)
		write(filepath.Join(resources, "local-install.json"), string(buf))
	}
	save()
	c := detect()
	require.Equal(t, Windows, c.Mode)
	require.Equal(t, receipt["bundleSHA256"], c.Installed.SHA256)
	w := c.Installer.(*windowsHost)
	offer, err := testFeed("v1.1.0").selectTarget("v1.1.0")
	require.NoError(t, err)
	_, err = w.args(offer, "../bad")
	require.ErrorIs(t, err, ErrInvalid)
	for key, value := range receipt {
		receipt[key] = "other"
		save()
		require.Equal(t, Pinned, detect().Mode, key)
		receipt[key] = value
	}
	receipt["access"] = "gh"
	save()
	require.Equal(t, Windows, detect().Mode)
	t.Setenv("AO_DAEMON_UPDATE_MODE", Pinned)
	require.Equal(t, Pinned, detect().Mode)
	t.Setenv("AO_DAEMON_UPDATE_MODE", Windows)
	run += ".other"
	require.Equal(t, Pinned, detect().Mode)
	run = strings.TrimSuffix(run, ".other")
	write(filepath.Join(root, "foreground"), "")
	require.Equal(t, Pinned, detect().Mode)
	write(helper, "changed")
	_, err = w.args(offer, uuid.NewString())
	require.ErrorIs(t, err, ErrInvalid)
}

func TestWindowsSwitchWaitsForWorkerAndReceipt(t *testing.T) {
	c, f := setup(t)
	c.Mode = Windows
	ctx := t.Context()
	c.Blockers = func(_ context.Context, report func(domain.UpdateBlocker)) {
		report(domain.UpdateBlocker{Kind: "startup"})
	}
	s := start(t, c)
	require.NoError(t, s.Request(ctx, c.HostID, "manual", f.offer.Tag, nil))
	s.Step(ctx)
	require.Positive(t, s.Status().NextIdleRetryAt())
	c.Blockers = func(context.Context, func(domain.UpdateBlocker)) {}
	s = start(t, c)
	require.Equal(t, "switching", s.Status().Phase)
	tx := s.Status().Transaction
	root := t.TempDir()
	w := &windowsHost{bare: bare{root: root, current: f.offer}}
	c.Installer, c.Installed, c.Gate = w, f.offer, new(dispatch.Gate)
	name, err := windows.UTF16PtrFromString(filepath.Join(root, ".deploy.lock"))
	require.NoError(t, err)
	lock, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.CREATE_ALWAYS, 0, 0)
	require.NoError(t, err)
	status := func(transaction string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, "update-status.json"),
			fmt.Appendf(nil, `{"transaction":%q,"tag":%q,"phase":"ready"}`, transaction, f.offer.Tag), 0600))
	}
	status(tx)
	s = start(t, c)
	require.False(t, c.Gate.Enter())
	require.NoError(t, windows.CloseHandle(lock))
	status(uuid.NewString())
	s.Step(ctx)
	require.Contains(t, s.Status().Reason, "Recovery required")
	status(tx)
	w.current.SHA256 = "changed"
	s.Step(ctx)
	require.False(t, c.Gate.Enter())
	w.current = f.offer
	s.Step(ctx)
	require.Equal(t, "ready", s.Status().LastResult)
	require.True(t, c.Gate.Enter())
	c.Gate.Leave()
}

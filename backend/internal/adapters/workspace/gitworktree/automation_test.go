package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/processalive"
)

func TestAutomationGitCancellationDrainsHelper(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX helper fixture")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "git")
	ready := filepath.Join(dir, "ready")
	// The helper inherits stderr. Bound its lifetime even on regression.
	require.NoError(t, os.WriteFile(script, []byte(`#!/bin/sh
for ready do :; done
sleep 8 >&2 &
echo $! > "$ready"
wait
`), 0700))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := automationGit(ctx, script, ready); done <- err }()
	var pid int
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(ready)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil && pid > 0
	}, 3*time.Second, 10*time.Millisecond)
	cancel()
	select {
	case err := <-done:
		require.Error(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Git helper retained the command pipe after cancellation")
	}
	require.Eventually(t, func() bool { return !processalive.Alive(pid) }, 2*time.Second, 10*time.Millisecond)
}

func TestAutomationRetryInterruptedRemoval(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	run := domain.AutomationRunID("occurrence")
	rec := domain.SessionRecord{ID: "s", ProjectID: "p", AutomationInvocation: true, AutomationRunID: &run, IsTerminated: true}
	root, err := ReserveAutomation(base, rec)
	require.NoError(t, err)
	rec.Metadata.WorkspacePath = filepath.Join(root, "checkout")
	pins := []domain.AutomationRepository{{RelativePath: "."}}
	// Crash after the validated tree moved out of the published location
	// and its Git links were removed, with one file left to reclaim.
	pending := root + ".removing"
	require.NoError(t, os.Rename(root, pending))
	require.NoError(t, os.Mkdir(filepath.Join(pending, "checkout"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(pending, "checkout", "left"), nil, 0600))
	_, err = ReserveAutomation(base, rec)
	require.Error(t, err)
	// A new tree at the old name is not part of that deletion.
	require.NoError(t, os.Mkdir(root, 0700))
	require.Error(t, ReclaimAutomation(ctx, base, rec, pins))
	require.DirExists(t, root)
	require.NoError(t, os.Remove(root))
	require.NoError(t, ReclaimAutomation(ctx, base, rec, pins))
	require.NoDirExists(t, pending)
	require.NoError(t, ReclaimAutomation(ctx, base, rec, pins))
	require.NoError(t, os.Mkdir(pending, 0700))
	foreign := filepath.Join(pending, "foreign")
	require.NoError(t, os.WriteFile(foreign, nil, 0600))
	require.Error(t, ReclaimAutomation(ctx, base, rec, pins))
	require.FileExists(t, foreign)
}

func TestAutomationRetryFinalUnlink(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	run := domain.AutomationRunID("occurrence")
	rec := domain.SessionRecord{ID: "s", ProjectID: "p", AutomationInvocation: true, AutomationRunID: &run, IsTerminated: true}
	root, err := ReserveAutomation(base, rec)
	require.NoError(t, err)
	pending := root + ".removing"
	require.NoError(t, os.Rename(root, pending))
	require.NoError(t, os.Rename(filepath.Join(pending, "owner"), pending+".owner"))
	foreign := filepath.Join(pending, "foreign")
	require.NoError(t, os.WriteFile(foreign, nil, 0600))
	require.Error(t, ReclaimAutomation(ctx, base, rec, nil))
	require.FileExists(t, foreign)
	require.NoError(t, os.Remove(foreign))
	require.NoError(t, ReclaimAutomation(ctx, base, rec, nil))
	require.NoDirExists(t, pending)
	require.NoFileExists(t, pending+".owner")
}

func TestAutomationBaseOwnership(t *testing.T) {
	run := domain.AutomationRunID("occurrence")
	rec := domain.SessionRecord{ID: "s", ProjectID: "p", AutomationInvocation: true, AutomationRunID: &run, IsTerminated: true}
	parent := t.TempDir()
	base := filepath.Join(parent, "Managed")
	root, err := ReserveAutomation(base, rec)
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(base)
	require.NoError(t, err)
	require.Equal(t, resolved, filepath.Dir(root))

	t.Run("redirected parent", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "redirect")
		if err := os.Symlink(parent, link); err != nil {
			t.Skipf("symlink creation unavailable: %v", err)
		}
		redirected := filepath.Join(link, "Managed")
		_, err := ReserveAutomation(redirected, rec)
		require.ErrorIs(t, err, ErrUnsafePath)
		require.ErrorIs(t, ReclaimAutomation(t.Context(), redirected, rec, nil), ErrUnsafePath)
		require.DirExists(t, root)
	})
	require.NoError(t, ReclaimAutomation(t.Context(), base, rec, nil))
}

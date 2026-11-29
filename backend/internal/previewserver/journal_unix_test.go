//go:build !windows

package previewserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestPreviewJournalFailureCannotBecomeUnownedExecution(t *testing.T) {
	for _, tc := range []struct {
		name                string
		failAt              int
		permanent, existing bool
	}{
		{name: "initial intent", failAt: 1},
		{name: "replacement intent", failAt: 1, existing: true},
		{name: "PID journal rollback", failAt: 2},
		{name: "PID journal and rollback journal uncertain", failAt: 2, permanent: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			registry := filepath.Join(dir, processRegistryFile)
			if tc.existing {
				if err := os.WriteFile(registry, []byte("[]"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			m := New(nil, dir)
			t.Cleanup(m.Close)
			writes := 0
			m.writeRegistry = func(path string, data []byte) error {
				writes++
				if writes == tc.failAt || tc.permanent && writes >= tc.failAt {
					return syscall.ENOSPC
				}
				return writeProcessRegistry(path, data)
			}
			workspace := writeLaunchFile(t, []Configuration{helperConfiguration("web", TargetApp)})
			status, err := m.Start(t.Context(), "task", workspace, "", nil)
			var serviceErr Error
			if !errors.As(err, &serviceErr) || serviceErr.Code != "PREVIEW_OWNERSHIP_FAILED" || status.State == StateReady {
				t.Fatalf("journal failure accepted launch: %+v %v", status, err)
			}
			if tc.failAt == 1 {
				m.mu.Lock()
				count := len(m.runs)
				m.mu.Unlock()
				if count != 0 {
					t.Fatal("intent failure launched execution")
				}
			}
			// A new manager cannot turn the previous daemon's lost PID update into
			// an empty registry and an affirmative stop receipt.
			restarted := New(nil, dir)
			t.Cleanup(restarted.Close)
			err = restarted.StopTaskPreview(context.Background(), "task")
			if tc.permanent && err == nil {
				t.Fatal("restart lost uncertain launch intent")
			}
			if !tc.permanent && err != nil {
				t.Fatalf("no launch / confirmed rollback should be stopped: %v", err)
			}
		})
	}
}

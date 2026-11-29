//go:build !windows

package previewserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
			if tc.permanent {
				if err == nil {
					t.Fatal("restart lost uncertain launch intent")
				}
				boot, bootErr := previewBootIdentity(t.Context())
				if bootErr != nil {
					t.Fatal(bootErr)
				}
				if len(restarted.pendingProcesses) != 1 {
					t.Fatal("lost intent")
				}
				intent := restarted.pendingProcesses[0]
				if intent.PID != 0 || intent.StartTime != "" || intent.BootID != boot {
					t.Fatalf("intent lacks pre-launch boot evidence: %+v", intent)
				}
			}
			if !tc.permanent && err != nil {
				t.Fatalf("no launch / confirmed rollback should be stopped: %v", err)
			}
		})
	}
}

func TestPreviewIntentRecoveryRequiresProvenLaterBoot(t *testing.T) {
	boot, err := previewBootIdentity(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, boot  string
		recoverable bool
	}{
		{"same boot", boot, false},
		{"missing boot evidence", "", false},
		{"previous boot", runtime.GOOS + ":00000000-0000-0000-0000-000000000000", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			registry := filepath.Join(dir, processRegistryFile)
			data, err := json.Marshal([]persistedProcess{{SessionID: "task", BootID: tc.boot}})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(registry, data, 0600); err != nil {
				t.Fatal(err)
			}
			// Reap cannot use a missing PID to signal anything. Each daemon restart
			// must re-evaluate the retained intent, including after a confirmed reboot.
			for attempt := range 2 {
				m := New(nil, dir)
				if attempt == 0 || !tc.recoverable {
					ctx, cancel := context.WithCancel(t.Context())
					cancel()
					if err := m.StopTaskPreview(ctx, "task"); err == nil {
						t.Fatal("cancelled evidence accepted")
					}
				}
				err := m.StopTaskPreview(t.Context(), "task")
				if (err == nil) != tc.recoverable {
					t.Fatalf("stop: %v", err)
				}
				persisted, err := os.ReadFile(registry)
				if err != nil {
					t.Fatal(err)
				}
				var entries []persistedProcess
				if err := json.Unmarshal(persisted, &entries); err != nil {
					t.Fatal(err)
				}
				if (len(entries) == 0) != tc.recoverable {
					t.Fatalf("registry: %s", persisted)
				}
				m.Close()
			}
		})
	}
}

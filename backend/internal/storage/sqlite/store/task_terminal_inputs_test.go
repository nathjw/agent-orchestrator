package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestTerminalInputEvidenceSurvivesRestart(t *testing.T) {
	for _, finished := range []bool{false, true} {
		t.Run(map[bool]string{false: "crash during write", true: "write returned before crash"}[finished], func(t *testing.T) {
			dir := t.TempDir()
			s, err := sqlite.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			seedProject(t, s, "task")
			row := sampleRecord("task")
			row.Mode = domain.SessionModeTUI
			row.Metadata.RuntimeLaunchID = "launch"
			row.Metadata.RuntimeHandleID = "handle"
			now := time.Now().UTC()
			row.Activity = domain.Activity{State: domain.ActivityIdle, LastActivityAt: now.Add(-time.Minute)}
			rec, err := s.CreateSession(t.Context(), row)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.BeginTaskTerminalInput(t.Context(), rec.ID, "input", "launch", "handle", now); err != nil {
				t.Fatal(err)
			}
			if finished {
				if err := s.FinishTaskTerminalInput(t.Context(), "input", now.Add(time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = sqlite.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			attempt := func(want error) {
				t.Helper()
				task := taskWorkflow(t, s, rec.ID)
				op, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "completion", domain.TaskComplete, "accepted", task.Revision, now.Add(time.Minute))
				if !errors.Is(err, want) {
					t.Fatalf("completion: %v want %v", err, want)
				}
				if err == nil {
					advanceTask(t, s, op, domain.TaskOperationCancelled)
				}
			}
			attempt(domain.ErrTaskUnsettled)
			rec = reloadSessionRecord(t, s, rec.ID)
			rec.Activity.LastActivityAt = now.Add(2 * time.Second)
			if err := s.UpdateSession(t.Context(), rec); err != nil {
				t.Fatal(err)
			}
			if finished {
				attempt(nil)
			} else {
				// A fresh idle fact cannot prove whether the interrupted I/O returned.
				attempt(domain.ErrTaskUnsettled)
				rec = reloadSessionRecord(t, s, rec.ID)
				rec.Activity.State = domain.ActivityExited
				if err := s.UpdateSession(t.Context(), rec); err != nil {
					t.Fatal(err)
				}
				attempt(nil) // Explicit exit is followed by the workflow's stop confirmation.
			}
		})
	}
}

func TestTerminalInputReceiptsPreserveConcurrentWritesAndGeneration(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "task")
	row := sampleRecord("task")
	row.Mode = domain.SessionModeTUI
	row.Metadata.RuntimeLaunchID = "launch"
	row.Metadata.RuntimeHandleID = "handle"
	now := time.Now().UTC()
	row.Activity = domain.Activity{State: domain.ActivityIdle, LastActivityAt: now.Add(-time.Minute)}
	rec, err := s.CreateSession(t.Context(), row)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"slow", "fast"} {
		if err := s.BeginTaskTerminalInput(t.Context(), rec.ID, id, "launch", "handle", now); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FinishTaskTerminalInput(t.Context(), "fast", now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	rec = reloadSessionRecord(t, s, rec.ID)
	rec.Activity.LastActivityAt = now.Add(4 * time.Second)
	if err := s.UpdateSession(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	task := taskWorkflow(t, s, rec.ID)
	if _, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "while-slow", domain.TaskComplete, "accepted", task.Revision, now); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatalf("unfinished sibling lost: %v", err)
	}
	// A delayed finish with an older clock sample cannot erase the newer watermark.
	if err := s.FinishTaskTerminalInput(t.Context(), "slow", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	rec = reloadSessionRecord(t, s, rec.ID)
	rec.Activity.LastActivityAt = now.Add(2 * time.Second)
	if err := s.UpdateSession(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	task = taskWorkflow(t, s, rec.ID)
	if _, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "old-idle", domain.TaskComplete, "accepted", task.Revision, now); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatalf("newest watermark lost: %v", err)
	}
	rec = reloadSessionRecord(t, s, rec.ID)
	rec.Metadata.RuntimeLaunchID = "replacement"
	if err := s.UpdateSession(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	if err := s.BeginTaskTerminalInput(t.Context(), rec.ID, "stale", "launch", "handle", now); !errors.Is(err, domain.ErrSessionChanged) {
		t.Fatalf("stale generation admitted: %v", err)
	}
	if err := s.BeginTaskTerminalInput(t.Context(), rec.ID, "current", "replacement", "handle", now.Add(5*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := s.FinishTaskTerminalInput(t.Context(), "slow", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	task = taskWorkflow(t, s, rec.ID)
	if _, _, err := s.BeginTaskOperation(t.Context(), rec.ID, "new-input", domain.TaskComplete, "accepted", task.Revision, now); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatalf("stale finish removed current input: %v", err)
	}
}

package sessionmanager

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestCompletionAfterManagerRestartRetainsTerminalInputFence(t *testing.T) {
	store := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := store.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := store.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch", RuntimeHandleID: "handle"}, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now.Add(-time.Minute)}, FirstSignalAt: now.Add(-time.Hour), CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	first := New(Deps{Store: store, DataDir: t.TempDir()})
	first.statusRecoveries[rec.ID] = statusRecovery{}
	release, ok := first.AcquireSessionInput(rec.ID)
	if !ok {
		t.Fatal("input rejected")
	}
	finish, err := first.BeginTerminalInput(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	release()
	// New manager has no terminalSubmission or raw-input timestamps in memory.
	restarted := New(Deps{Store: store, DataDir: t.TempDir()})
	restarted.statusRecoveries[rec.ID] = statusRecovery{} // A live runtime passed its startup probe.
	task, _, err := store.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, err := restarted.ApplyTaskCommand(t.Context(), taskworkflow.Request{TaskID: rec.ID, RequestID: "restart-complete", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
	if !errors.Is(err, domain.ErrTaskUnsettled) || got.Operation != nil || got.Lifecycle != domain.TaskOpen {
		t.Fatalf("restart lost pending input: %+v %v", got, err)
	}
}

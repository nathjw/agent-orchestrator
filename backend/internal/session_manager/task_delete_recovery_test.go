package sessionmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type heldTaskDeleteStore struct {
	*sqlite.Store
	entered chan struct{}
	proceed chan struct{}
}

func (s *heldTaskDeleteStore) DeleteTerminatedSession(ctx context.Context, id domain.SessionID) (bool, error) {
	close(s.entered)
	select {
	case <-s.proceed:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	return s.Store.DeleteTerminatedSession(ctx, id)
}

func TestArchivedTaskDeletionRejectsRecoveryOwnerAndReleasesLocalLock(t *testing.T) {
	store := &heldTaskDeleteStore{Store: sqlitetest.MustOpen(t), entered: make(chan struct{}), proceed: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	now := time.Now().UTC()
	if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, IsTerminated: true, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := store.GetTaskWorkflow(ctx, rec.ID)
	if err != nil || task.Lifecycle != domain.TaskArchived {
		t.Fatalf("archived fixture: %+v %v", task, err)
	}
	op, _, err := store.BeginTaskOperation(ctx, task.TaskID, "repeat-kill", domain.TaskStopAndArchive, "", task.Revision, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping, domain.TaskOperationRecovery} {
		op, err = store.AdvanceTaskOperation(ctx, op.ID, op.Revision, phase, "unknown stop", now)
		if err != nil {
			t.Fatal(err)
		}
	}
	m := New(Deps{Store: store, DataDir: t.TempDir()})
	deleted := make(chan error, 1)
	go func() { deleted <- m.DeleteSession(ctx, rec.ID, false) }()
	select {
	case <-store.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Delete owns agentOperationKill now; recovery must acquire the same lock.
	recovered := make(chan error, 1)
	go func() { _, err := m.ResumeTaskOperation(ctx, op.ID); recovered <- err }()
	close(store.proceed)
	if err := <-deleted; !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("delete waited or removed owned history: %v", err)
	}
	if err := <-recovered; err != nil {
		t.Fatalf("recovery could not acquire released delete lock: %v", err)
	}
	task, found, err := store.GetTaskWorkflow(ctx, rec.ID)
	if err != nil || !found || task.Operation != nil || task.Lifecycle != domain.TaskArchived {
		t.Fatalf("recovery result: %+v %v %v", task, found, err)
	}
}

package reaper

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestRecoveryOwnershipDoesNotBlockUnrelatedRuntimeObservation(t *testing.T) {
	store := sqlitetest.MustOpen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	now := time.Now().UTC()
	if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	var rows []domain.SessionRecord
	for range 2 {
		rec, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch", RuntimeHandleID: "handle"}, Activity: domain.Activity{State: domain.ActivityActive, LastActivityAt: now.Add(-time.Hour)}, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, rec)
	}
	task, _, err := store.GetTaskWorkflow(ctx, rows[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	op, _, err := store.BeginTaskOperation(ctx, task.TaskID, "stop", domain.TaskStopAndArchive, "", task.Revision, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping, domain.TaskOperationRecovery} {
		op, err = store.AdvanceTaskOperation(ctx, op.ID, op.Revision, phase, "unknown stop", now)
		if err != nil {
			t.Fatal(err)
		}
	}
	manager := lifecycle.New(store, nil)
	// Deliberately put the recovery-owned task first in the shared serial loop.
	r := New(manager, fakeSessions{rows: rows}, fakeRuntime{alive: false}, Config{Logger: quietLogger()})
	for range 2 {
		if err := r.Tick(ctx); err != nil {
			t.Fatal(err)
		}
		if err := ctx.Err(); err != nil {
			t.Fatalf("recovery blocked reaper: %v", err)
		}
	}
	for i, row := range rows {
		got, _, err := store.GetSession(ctx, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := domain.ActivityActive
		if i == 1 {
			want = domain.ActivityExited
		}
		if got.Activity.State != want {
			t.Fatalf("task %s activity=%s want=%s", row.ID, got.Activity.State, want)
		}
	}
	// Stale probes must remain harmless after another launch takes ownership.
	if _, err := store.MutateSessionRecord(ctx, rows[1].ID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Metadata.RuntimeLaunchID = "replacement"
		rec.Activity.State = domain.ActivityActive
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.ApplyRuntimeObservation(ctx, rows[1].ID, ports.RuntimeFacts{LaunchID: "launch", Runtime: ports.ProbeDead}); err != nil {
		t.Fatal(err)
	}
	got, _, err := store.GetSession(ctx, rows[1].ID)
	if err != nil || got.Activity.State != domain.ActivityActive {
		t.Fatalf("stale probe applied: %+v %v", got, err)
	}
}

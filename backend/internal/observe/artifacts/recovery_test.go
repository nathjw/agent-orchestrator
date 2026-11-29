package artifacts

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

func TestPollDefersRecoveryOwnedArtifactsAndRefreshesOtherTask(t *testing.T) {
	s := sqlitetest.MustOpen(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	now := time.Now().UTC()
	if err := s.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	var sessions []domain.SessionRecord
	for range 2 {
		dir := t.TempDir()
		r, err := s.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, Mode: domain.SessionModeTUI, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{ArtifactDir: dir}, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("new artifact"), 0600); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, r)
	}
	task, _, err := s.GetTaskWorkflow(ctx, sessions[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	effect := &artifactStopEffects{err: errors.New("uncertain shutdown")}
	engine := taskworkflow.New(s, effect)
	task, err = engine.Run(ctx, taskworkflow.Request{TaskID: task.TaskID, RequestID: "held", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: task.Revision})
	if err == nil || task.Operation == nil || task.Operation.Phase != domain.TaskOperationRecovery {
		t.Fatalf("setup: %+v %v", task, err)
	}
	op := *task.Operation

	life := lifecycle.New(s, nil)
	versions := artifactversions.New(s, t.TempDir(), nil)
	observer := New(fakeSessions{rows: sessions}, life, versions, Config{})
	// Both output read repair and version tracking must return promptly while
	// retaining transaction-time ownership checks. Poll twice to settle versions.
	if err := life.ReconcileSessionOutputType(ctx, sessions[0].ID); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("busy repair: %v", err)
	}
	for range 2 {
		if err := observer.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if ctx.Err() != nil {
		t.Fatalf("poll waited for recovery: %v", ctx.Err())
	}
	held, _, err := s.GetSession(ctx, sessions[0].ID)
	if err != nil || held.OutputType == domain.SessionOutputArtifact {
		t.Fatalf("busy task mutated: %+v %v", held, err)
	}
	for i, r := range sessions {
		rows, err := s.ListLatestSessionArtifactVersions(ctx, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != i {
			t.Fatalf("task %d versions=%d", i, len(rows))
		}
	}
	other, _, err := s.GetSession(ctx, sessions[1].ID)
	if err != nil || other.OutputType != domain.SessionOutputArtifact {
		t.Fatalf("unrelated artifact not refreshed: %+v %v", other, err)
	}
	// Releasing ownership lets the next polls capture the deferred artifact.
	effect.err = nil
	if _, err := engine.Resume(ctx, op.ID); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := observer.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	held, _, err = s.GetSession(ctx, sessions[0].ID)
	rows, versionErr := s.ListLatestSessionArtifactVersions(ctx, held.ID)
	if err != nil || versionErr != nil || held.OutputType != domain.SessionOutputArtifact || len(rows) != 1 {
		t.Fatalf("deferred retry: %+v versions=%d err=%v/%v", held, len(rows), err, versionErr)
	}
}

type artifactStopEffects struct{ err error }

func (*artifactStopEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (e *artifactStopEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return e.err
}

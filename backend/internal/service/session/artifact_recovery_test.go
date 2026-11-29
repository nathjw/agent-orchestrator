package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestGetAndListPreserveArtifactsWhenRepairIsDeferred(t *testing.T) {
	for _, change := range []string{"registration and directory backfill", "rename"} {
		for _, phase := range []domain.TaskOperationPhase{domain.TaskOperationRequested, domain.TaskOperationRecovery} {
			t.Run(change+"/"+string(phase), func(t *testing.T) {
				ctx := t.Context()
				st := sqlitetest.MustOpen(t)
				now := time.Now().UTC()
				if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
					t.Fatal(err)
				}
				rec, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
				if err != nil {
					t.Fatal(err)
				}
				dataDir := t.TempDir()
				dir := filepath.Join(dataDir, "artifacts", string(rec.ID))
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte("visible artifact"), 0600); err != nil {
					t.Fatal(err)
				}
				tracker := artifactversions.New(st, dataDir, nil)
				wanted := "report.md"
				if change == "rename" {
					if _, err := tracker.Track(ctx, rec, nil); err != nil {
						t.Fatal(err)
					}
					wanted = "renamed.md"
					if err := os.Rename(filepath.Join(dir, "report.md"), filepath.Join(dir, wanted)); err != nil {
						t.Fatal(err)
					}
				}
				task, _, err := st.GetTaskWorkflow(ctx, rec.ID)
				if err != nil {
					t.Fatal(err)
				}
				op, _, err := st.BeginTaskOperation(ctx, rec.ID, "held", domain.TaskStopAndArchive, "", task.Revision, now)
				if err != nil {
					t.Fatal(err)
				}
				if phase == domain.TaskOperationRecovery {
					for _, next := range []domain.TaskOperationPhase{domain.TaskOperationDraining, domain.TaskOperationStopping, domain.TaskOperationRecovery} {
						op, err = st.AdvanceTaskOperation(ctx, op.ID, op.Revision, next, "unconfirmed shutdown", now)
						if err != nil {
							t.Fatal(err)
						}
					}
				}
				// Bound the reads, independently of migration/fixture setup under -race.
				ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				defer cancel()
				svc := NewWithDeps(Deps{Store: st, DataDir: dataDir, ArtifactTracker: tracker, OutputTypeReconciler: lifecycle.New(st, nil, lifecycle.WithDataDir(dataDir))})
				assertFiles := func(got domain.Session, err error) {
					t.Helper()
					if err != nil || len(got.ArtifactFiles) != 1 || got.ArtifactFiles[0].Path != wanted || got.OutputType != domain.SessionOutputArtifact || got.Metadata.ArtifactDir != dir {
						t.Fatalf("read lost observed artifacts: %+v %v", got, err)
					}
				}
				got, err := svc.Get(ctx, rec.ID)
				assertFiles(got, err)
				listed, err := svc.List(ctx, ListFilter{ProjectID: "p"})
				if err != nil || len(listed) != 1 {
					t.Fatalf("list: %+v %v", listed, err)
				}
				assertFiles(listed[0], nil)
				persisted, _, err := st.GetSession(ctx, rec.ID)
				if err != nil || persisted.Metadata.ArtifactDir != "" || persisted.OutputType.HasArtifact() {
					t.Fatalf("repair bypassed ownership: %+v %v", persisted, err)
				}
				rows, err := st.ListSessionArtifacts(ctx, rec.ID)
				if err != nil {
					t.Fatal(err)
				}
				if change == "rename" {
					if len(rows) != 1 || rows[0].Path != "report.md" {
						t.Fatalf("rename persisted under owner: %+v", rows)
					}
				} else if len(rows) != 0 {
					t.Fatalf("registration persisted under owner: %+v", rows)
				}
			})
		}
	}
}

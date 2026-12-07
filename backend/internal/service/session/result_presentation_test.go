package session

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestResultPresentationPinsEvidenceAndRetainsIdentity(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	dataDir := t.TempDir()
	now := time.Now()
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(dataDir, "artifacts", string(rec.ID))
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"report.md", "before.png", "diagnostic.log"} {
		if err = os.WriteFile(filepath.Join(dir, path), []byte("saved evidence"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tracker := artifactversions.New(st, dataDir, nil)
	svc := NewWithDeps(Deps{Store: st, DataDir: dataDir, ArtifactTracker: tracker})
	input := domain.ArtifactPresentInput{RequestID: "one", Paths: []string{"report.md", "before.png", "diagnostic.log"}, Show: true, Results: []domain.PlanningReference{{Kind: "artifact", Reference: "report.md", Supporting: []domain.PlanningReference{{Kind: "artifact", Reference: "before.png", Caption: "Before", Group: "Comparison"}, {Kind: "artifact", Reference: "diagnostic.log", Caption: "Diagnostic"}}}}}
	got, err := svc.PresentArtifacts(t.Context(), rec.ID, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 1 || got.Results[0].Version != 1 || got.Results[0].Supporting[1].Version != 1 {
		t.Fatalf("missing pinned evidence %+v", got)
	}
	wf, _, err := st.GetTaskWorkflow(t.Context(), rec.ID)
	if err != nil || wf.OutputReady || len(wf.PlanningResults) != 1 {
		t.Fatal(wf, err)
	}
	saved := got.Results[0]
	if err = os.Rename(filepath.Join(dir, "report.md"), filepath.Join(dir, "renamed.md")); err != nil {
		t.Fatal(err)
	}
	if _, err = svc.Get(t.Context(), rec.ID); err != nil {
		t.Fatal(err)
	}
	again, err := svc.PresentArtifacts(t.Context(), rec.ID, domain.ArtifactPresentInput{RequestID: "renamed", Results: []domain.PlanningReference{saved}})
	if err != nil {
		t.Fatal(err)
	}
	if again.Results[0].Reference != "renamed.md" || again.Results[0].ArtifactID != saved.ArtifactID {
		t.Fatalf("rename lost identity: %+v", again)
	}
	if err = os.Remove(filepath.Join(dir, "renamed.md")); err != nil {
		t.Fatal(err)
	}
	retry, err := svc.PresentArtifacts(t.Context(), rec.ID, input)
	if err != nil || retry.Results[0].ArtifactID != saved.ArtifactID {
		t.Fatal("receipt lost after delete", retry, err)
	}
}

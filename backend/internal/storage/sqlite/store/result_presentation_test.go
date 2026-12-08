package store_test

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestResultPresentationPersistsHierarchyWithoutDelivery(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	root := planningSession(t, s, "")
	child, err := s.CreateSession(t.Context(), domain.SessionRecord{TaskParentID: root.ID, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	for id, paths := range map[domain.SessionID][]domain.SessionArtifactRegistration{root.ID: {{Path: "report.md"}, {Path: "second.md"}}, child.ID: {{Path: "before.png"}, {Path: "after.png"}}} {
		if _, _, err = s.AddSessionArtifacts(t.Context(), id, paths, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	refs := []domain.PlanningReference{{Kind: "artifact", Reference: "report.md", Caption: "Main findings", Supporting: []domain.PlanningReference{{Kind: "artifact", SessionID: child.ID, Reference: "before.png", Caption: "Before", Group: "Settings"}, {Kind: "artifact", SessionID: child.ID, Reference: "after.png", Caption: "After", Group: "Settings"}}}, {Kind: "artifact", Reference: "second.md"}}
	if _, err = s.ReserveArtifactOperation(t.Context(), root.ID, "present", "{}"); err != nil {
		t.Fatal(err)
	}
	result, err := s.CompleteArtifactOperation(t.Context(), root.ID, domain.ArtifactPresentResult{RequestID: "present", Results: refs}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CompleteArtifactOperation(t.Context(), root.ID, result, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	wf := taskWorkflow(t, s, root.ID)
	if wf.OutputReady || wf.Lifecycle != domain.TaskOpen || len(wf.PlanningResults) != 1 {
		t.Fatalf("presentation affected lifecycle or duplicated: %+v", wf)
	}
	got := wf.PlanningResults[0]
	if !got.PresentationOnly || len(got.References) != 2 || got.References[0].Supporting[0].Caption != "Before" || got.References[0].Supporting[1].SessionID != child.ID || got.References[0].Supporting[1].ArtifactID == "" {
		t.Fatalf("lost hierarchy: %+v", got)
	}
	if _, _, err = s.BeginTaskOperation(t.Context(), root.ID, "accept", domain.TaskComplete, "prs_settled", wf.Revision, time.Now()); err == nil {
		t.Fatal("presentation authorized completion")
	}
}

func TestResultPresentationRejectsForeignAndMalformedEvidence(t *testing.T) {
	s, p := queueFixture(t)
	root := planningSession(t, s, p)
	other := planningSession(t, s, p)
	for _, id := range []domain.SessionID{root.ID, other.ID} {
		if _, _, err := s.AddSessionArtifacts(t.Context(), id, []domain.SessionArtifactRegistration{{Path: "report.md"}}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	invalid := []domain.PlanningReference{
		{Kind: "artifact", Reference: "report.md", SessionID: other.ID},
		{Kind: "artifact", Reference: "report.md", ProjectID: "other-host-project"},
		{Kind: "artifact", Reference: "report.md", ArtifactID: "wrong-id"},
		{Kind: "artifact", Reference: "report.md", Version: 99},
		{Kind: "response", Reference: "missing"},
		{Kind: "proposal", Reference: "missing"},
	}
	for _, ref := range invalid {
		if _, err := s.ValidatePresentationReferences(t.Context(), root.ID, []domain.PlanningReference{{Kind: "artifact", Reference: "report.md", Supporting: []domain.PlanningReference{ref}}}); err == nil {
			t.Fatalf("accepted foreign evidence %+v", ref)
		}
	}
	if taskWorkflow(t, s, root.ID).OutputReady {
		t.Fatal("invalid result affected completion")
	}
}

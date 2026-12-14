package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

func TestTaskTypePersistenceInheritanceAndMutationGuards(t *testing.T) {
	for _, typ := range []domain.TaskType{"", domain.TaskPlanning, domain.TaskPRReview} {
		t.Run(string(typ), func(t *testing.T) {
			s := newTestStore(t)
			seedProject(t, s, "p")
			rec := sampleRecord("p")
			rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = typ, false, false
			parent, err := s.CreateSession(t.Context(), rec)
			if err != nil {
				t.Fatal(err)
			}
			if parent.TaskType != typ.WithDefault() {
				t.Fatalf("create type: %q", parent.TaskType)
			}
			rec.TaskType, rec.TaskParentID = "", parent.ID
			child, err := s.CreateSession(t.Context(), rec)
			if err != nil {
				t.Fatal(err)
			}
			for _, id := range []domain.SessionID{parent.ID, child.ID} {
				got, found, err := s.GetSession(t.Context(), id)
				if err != nil || !found || got.TaskType != typ.WithDefault() {
					t.Fatalf("get type: %+v %v", got, err)
				}
				if typ == "" {
					continue
				}
				for _, setter := range []func() error{
					func() error { _, e := s.SetSessionAutoReview(t.Context(), id, true, time.Now()); return e },
					func() error { _, e := s.SetSessionAutoInjectCI(t.Context(), id, true, time.Now()); return e },
					func() error { _, e := s.SetSessionAutoInjectReview(t.Context(), id, true, time.Now()); return e },
				} {
					if err := setter(); !errors.Is(err, domain.ErrTaskTypeIneligible) {
						t.Fatalf("setter bypass: %v", err)
					}
				}
			}
			if typ != "" {
				if _, err := s.SetTaskAutoMerge(t.Context(), parent.ID, true, 0); !errors.Is(err, domain.ErrTaskTypeIneligible) {
					t.Fatalf("auto merge bypass: %v", err)
				}
				parent.AutoInjectCI = true
				if err := s.UpdateSession(t.Context(), parent); !errors.Is(err, domain.ErrTaskTypeIneligible) {
					t.Fatalf("general update bypass: %v", err)
				}
				parent.AutoInjectCI = false
			}
			parent.TaskType = "invented"
			if err := s.UpdateSession(t.Context(), parent); err == nil {
				t.Fatal("in-place type conversion allowed")
			}
			rows, err := s.ListSessions(t.Context(), "p")
			if err != nil || len(rows) != 2 {
				t.Fatalf("list: %v %v", rows, err)
			}
			for _, row := range rows {
				if row.TaskType != typ.WithDefault() {
					t.Fatalf("list lost type: %+v", row)
				}
			}
		})
	}
}

func TestTaskTypeQueuePersistence(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	s, p := queueFixture(t)
	for _, typ := range []domain.TaskType{"", domain.TaskPlanning, domain.TaskPRReview} {
		settings := queueSettings()
		settings.TaskType = typ
		item, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: string(typ.WithDefault()), CreationHash: "hash", ProjectID: p, LaneID: "lane-a", Prompt: "Brief", Settings: settings, CreatedAt: time.Now()})
		if err != nil {
			t.Fatal(err)
		}
		if got := readQueueItem(t, s, item.ID); got.Settings.TaskType != typ.WithDefault() {
			t.Fatalf("lost queue type: %+v", got)
		}
		if typ == "" {
			continue
		}
		item.Settings.AutoMerge = true
		if err := s.EditWorkQueueItem(t.Context(), item); err == nil {
			t.Fatal("invalid queue automation accepted")
		}
	}
}

func TestTaskTypeSurvivesStoreRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPRReview, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	rec, err = s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, found, err := s.GetSession(t.Context(), rec.ID)
	if err != nil || !found || got.TaskType != domain.TaskPRReview {
		t.Fatalf("restart lost type: %+v %v", got, err)
	}
}

func TestInitialReviewCreationIsAtomicAndRetryKeepsHead(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "p")
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPRReview, false, false
	rec.ClientRequestID, rec.ClientRequestHash = "review-create", "hash"
	archive := false
	rec.InitialReviewArchive = &archive
	rec.InitialReviewBrief = "Check cancellation races\n\nAttached files:\n- .ao/attachments/attachment-1.md"
	rec.InitialReviewPR = &domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "original", Provider: "github", Host: "github.com", Repo: "o/r", SessionID: "someone-else"}
	created, fresh, err := s.CreateClientRequestSession(t.Context(), rec)
	if err != nil || !fresh {
		t.Fatal(created, fresh, err)
	}
	wf := taskWorkflow(t, s, created.ID)
	if wf.ReviewAutoArchiveOnMerge || wf.Lifecycle != domain.TaskOpen || len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].Brief != rec.InitialReviewBrief || wf.ReviewRequests[0].TargetSHA != "original" || wf.ReviewRequests[0].PR.SessionID != "" {
		t.Fatalf("lost initial workflow: %+v", wf)
	}
	rec.InitialReviewPR.HeadSHA = "new"
	again, fresh, err := s.CreateClientRequestSession(t.Context(), rec)
	if err != nil || fresh || again.ID != created.ID {
		t.Fatal(again, fresh, err)
	}
	wf = taskWorkflow(t, s, created.ID)
	if len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].TargetSHA != "original" {
		t.Fatal("retry replaced initial head", wf)
	}
	rec.ClientRequestID = "invalid-review"
	rec.InitialReviewPR.HeadSHA = ""
	if _, _, err = s.CreateClientRequestSession(t.Context(), rec); err == nil {
		t.Fatal("invalid target accepted")
	}
	if _, found, err := s.GetSessionByClientRequestID(t.Context(), rec.ClientRequestID); err != nil || found {
		t.Fatal("partial session persisted", found, err)
	}
}

func TestPreparedReviewKeepsWorkspaceAndInitialSettings(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "p")
	prepared := sampleRecord("p")
	prepared.IsTaskPreparation = true
	prep, err := s.CreateSession(t.Context(), prepared)
	if err != nil {
		t.Fatal(err)
	}
	rec := sampleRecord("p")
	rec.TaskType, rec.AutoInjectCI, rec.AutoInjectReview = domain.TaskPRReview, false, false
	rec.ReviewerHarness = domain.ReviewerCodex
	rec.ReviewerConfig = domain.AgentConfig{Model: "chosen", Effort: "high"}
	archive := false
	rec.InitialReviewArchive = &archive
	rec.InitialReviewPR = &domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "head"}
	rec.InitialReviewBrief = "Check prepared attachments\n\nAttached files:\n- .ao/attachments/attachment-1.png"
	for i := range 2 {
		ok, err := s.PromoteTaskPreparation(t.Context(), prep.ID, rec)
		if err != nil || ok != (i == 0) {
			t.Fatal(ok, err)
		}
	}
	saved, found, err := s.GetSession(t.Context(), prep.ID)
	if err != nil || !found || saved.Metadata.WorkspacePath != prep.Metadata.WorkspacePath || saved.ReviewerHarness != domain.ReviewerCodex || saved.ReviewerConfig.Model != "chosen" {
		t.Fatal("lost preparation", saved, err)
	}
	wf := taskWorkflow(t, s, prep.ID)
	if wf.ReviewAutoArchiveOnMerge || len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].Brief != rec.InitialReviewBrief {
		t.Fatal("lost initial review", wf)
	}
}

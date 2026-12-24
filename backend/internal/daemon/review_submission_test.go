package daemon

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type idBoundFeedbackProvider struct{ feedbackProvider }

func (*idBoundFeedbackProvider) HasPublishedReview(_ context.Context, ref ports.SCMPRRef, id string) (bool, error) {
	return ref.Number == 76 && id == "987", nil
}

func TestInvalidReviewIDCanBeCorrectedBeforeCompletionAndAdmission(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	worker, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := st.UpsertReview(t.Context(), domain.Review{ID: "review", SessionID: worker.ID, ProjectID: "p", Harness: domain.ReviewerCodex, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	pr := domain.PullRequest{URL: "https://github.com/o/r/pull/76", Provider: "github", Repo: "o/r", Number: 76, HeadSHA: "new"}
	run := domain.ReviewRun{ID: "run", ReviewID: "review", SessionID: worker.ID, Harness: domain.ReviewerCodex, PRURL: pr.URL, TargetSHA: "old", Status: domain.ReviewRunRunning, CreatedAt: now}
	if err := st.InsertReviewRun(t.Context(), run); err != nil {
		t.Fatal(err)
	}
	p := &idBoundFeedbackProvider{feedbackProvider{observation: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{HeadSHA: "new"}}}}
	svc := reviewsvc.New(nil, st, reviewsvc.WithPublicationVerifier(func(ctx context.Context, run domain.ReviewRun, id string, _ ports.SCMReviewPublicationVerifier) error {
		found, err := reviewPublished(ctx, p, pr, id)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("review does not belong to this PR")
		}
		return nil
	}))
	for _, id := range []string{"PRR_wrong-format", "123"} {
		if _, err := svc.Submit(t.Context(), worker.ID, run.ID, domain.VerdictChangesRequested, "fix", id); !errors.Is(err, reviewsvc.ErrInvalid) {
			t.Fatalf("bad ID accepted: %s %v", id, err)
		}
		saved, _, err := st.GetReviewRun(t.Context(), run.ID)
		if err != nil || saved.Status != domain.ReviewRunRunning || saved.GithubReviewID != "" {
			t.Fatalf("bad ID poisoned saved result: %+v %v", saved, err)
		}
	}
	saved, err := svc.Submit(t.Context(), worker.ID, run.ID, domain.VerdictChangesRequested, "fix", " 000987 ")
	if err != nil || saved.GithubReviewID != "987" || saved.Status != domain.ReviewRunComplete {
		t.Fatalf("corrected result not accepted: %+v %v", saved, err)
	}
	if err := checkReviewFeedback(t.Context(), p, pr, saved); err != nil {
		t.Fatalf("corrected result still blocks admission: %v", err)
	}
	if _, err := svc.Submit(t.Context(), worker.ID, run.ID, domain.VerdictChangesRequested, "fix", " 000987 "); err != nil {
		t.Fatalf("canonicalized submission retry failed: %v", err)
	}
}

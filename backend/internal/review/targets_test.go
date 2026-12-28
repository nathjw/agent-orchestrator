package review

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

func TestIndependentReviewOwnershipRestartAndExplicitNextHead(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	st := newSQLiteReviewStore(t)
	owner := liveWorker()
	seedReviewWorker(t, st, owner)
	reviewer := liveWorker()
	reviewer.ID = "mer-2"
	reviewer.TaskType = domain.TaskPRReview
	reviewer.AutoReviewEnabled = false
	reviewer.AutoInjectCI = false
	reviewer.AutoInjectReview = false
	seedReviewWorker(t, st, reviewer)
	pr := domain.PullRequest{URL: "https://github.com/o/r/pull/1", SessionID: owner.ID, Provider: "github", Host: "github.com", Repo: "o/r", Number: 1, HeadSHA: "sha1", UpdatedAt: time.Now()}
	if err := st.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	before, _, _ := st.GetSession(t.Context(), owner.ID)
	req, err := st.SaveReviewRequest(t.Context(), domain.NewReviewTarget(reviewer.ID, reviewer.ProjectID, pr, time.Now()), "first", false)
	if err != nil {
		t.Fatal(err)
	}
	launcher := &panelLauncher{}
	makeEngine := func() *Engine {
		return New(Deps{Store: st, Sessions: st, PRs: st, Projects: fakeProjects{}, Launcher: launcher, FeedbackCheck: func(context.Context, domain.PullRequest) error {
			return errors.New("owner feedback must not gate independent review")
		}})
	}
	e := makeEngine()
	result, err := e.TriggerWithOptions(t.Context(), reviewer.ID, TriggerOptions{RequestedReview: &req, Rerun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created || result.Run.ID != req.ID || result.Run.TargetSHA != "sha1" || len(launcher.specs) != 1 || !launcher.specs[0].InternalOnly || !launcher.specs[0].Independent {
		t.Fatalf("wrong attempt: %+v %+v", result, launcher.specs)
	}
	// Fresh engine after restart must use the durable run, including failed or cancelled attempts.
	for _, status := range []domain.ReviewRunStatus{domain.ReviewRunRunning, domain.ReviewRunComplete} {
		if status == domain.ReviewRunComplete {
			if _, err := st.UpdateReviewRunResult(t.Context(), req.ID, status, domain.VerdictChangesRequested, "findings", "", false); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := makeEngine().TriggerWithOptions(t.Context(), reviewer.ID, TriggerOptions{RequestedReview: &req, Rerun: true}); err != nil {
			t.Fatal(err)
		}
	}
	if len(launcher.specs) != 1 {
		t.Fatal("restart launched duplicate attempt")
	}
	wf, _, err := st.GetTaskWorkflow(t.Context(), reviewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if wf.Lifecycle != domain.TaskOpen || len(wf.ReviewRequests) != 1 || wf.ReviewRequests[0].Status != "completed" || wf.ReviewRequests[0].Result.Verdict != domain.VerdictChangesRequested {
		t.Fatalf("review completion: %+v", wf)
	}
	owned, _ := st.ListPRsBySession(t.Context(), owner.ID)
	reviewOwned, _ := st.ListPRsBySession(t.Context(), reviewer.ID)
	after, _, _ := st.GetSession(t.Context(), owner.ID)
	if len(owned) != 1 || len(reviewOwned) != 0 || before.AutoReviewEnabled != after.AutoReviewEnabled || before.AutoInjectReview != after.AutoInjectReview || before.Metadata != after.Metadata {
		t.Fatal("independent review mutated ownership or donor")
	}
	coverage, err := st.ListCurrentHeadReviewRunsForSession(t.Context(), owner.ID)
	if err != nil || len(coverage) != 0 {
		t.Fatalf("independent result became owner coverage: %+v %v", coverage, err)
	}
	pr.HeadSHA = "sha2"
	if err := st.WriteSCMObservation(t.Context(), pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	pending, err := st.ListPendingReviewRequests(t.Context())
	if err != nil || len(pending) != 0 {
		t.Fatalf("head change scheduled work: %+v %v", pending, err)
	}
	retry, err := st.SaveReviewRequest(t.Context(), domain.NewReviewTarget(reviewer.ID, reviewer.ProjectID, pr, time.Now()), "first", false)
	if err != nil || retry.ID != req.ID || retry.TargetSHA != "sha1" {
		t.Fatalf("retry changed identity: %+v %v", retry, err)
	}
	next, err := st.SaveReviewRequest(t.Context(), domain.NewReviewTarget(reviewer.ID, reviewer.ProjectID, pr, time.Now()), "second", false)
	if err != nil {
		t.Fatal(err)
	}
	state, err := e.List(t.Context(), reviewer.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Reviews) != 1 || state.Reviews[0].TargetSHA != "sha2" || state.Reviews[0].Status == ReviewStateUpToDate {
		t.Fatalf("stale coverage: %+v", state.Reviews)
	}
	if next.ID == req.ID || next.TargetSHA != "sha2" {
		t.Fatalf("new attempt: %+v", next)
	}
	if err := st.FailReviewRequest(t.Context(), next.ID, "cancelled", "cancelled"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TriggerWithOptions(t.Context(), reviewer.ID, TriggerOptions{RequestedReview: &next, Rerun: true}); err == nil {
		t.Fatal("cancelled pending request launched")
	}
	if len(launcher.specs) != 1 {
		t.Fatal("cancellation race launched reviewer")
	}
}

func TestIndependentReviewPromptPublicationPolicy(t *testing.T) {
	for _, internal := range []bool{false, true} {
		prompt, _ := reviewTexts(LaunchSpec{ReviewBrief: "Check cancellation races", Independent: true, InternalOnly: internal, RunID: "run", WorkerID: "review-task", TargetSHA: "verified-head", PRURL: "https://github.com/o/r/pull/1"})
		if !strings.Contains(prompt, "Check cancellation races") || !strings.Contains(prompt, "verified-head") || !strings.Contains(prompt, "Review completion leaves the task open") {
			t.Fatal(prompt)
		}
		if internal == strings.Contains(prompt, "gh api --method POST") {
			t.Fatalf("publication policy lost: %s", prompt)
		}
	}
}

func TestIndependentReviewPanelAndRestorationPreservePolicy(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	worker.TaskType = domain.TaskPRReview
	worker.Metadata.Prompt = "Review against .ao/attachments/attachment-1.md"
	worker.AutoReviewEnabled, worker.AutoInjectCI, worker.AutoInjectReview = false, false, false
	seedReviewWorker(t, st, worker)
	req, err := st.SaveReviewRequest(t.Context(), domain.NewReviewTarget(worker.ID, worker.ProjectID, domain.PullRequest{URL: "https://github.com/o/r/pull/1", Number: 1, HeadSHA: "sha1"}, time.Now()), "panel", false)
	if err != nil {
		t.Fatal(err)
	}
	launcher := &panelLauncher{}
	deps := Deps{Store: st, Sessions: st, PRs: st, Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}}, Launcher: launcher}
	e := New(deps)
	result, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{RequestedReview: &req, Rerun: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Run.ID != req.ID || len(launcher.specs) != 2 {
		t.Fatalf("panel: %+v launches=%d", result, len(launcher.specs))
	}
	runs, err := st.ListReviewRunsBySession(t.Context(), worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		spec, err := e.restoredReviewPolicy(t.Context(), worker, LaunchSpec{PreviousRuns: []domain.ReviewRun{run}})
		if err != nil || !spec.Independent || !spec.InternalOnly || spec.ReviewBrief != worker.Metadata.Prompt {
			t.Fatalf("restored policy: %+v %v", spec, err)
		}
		if run.ParentRunID != "" {
			if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictChangesRequested, "finding", "", false); err != nil {
				t.Fatal(err)
			}
		}
	}
	e = New(deps)
	for range 2 {
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(launcher.specs) != 3 {
		t.Fatalf("duplicate or missing synthesis: %d", len(launcher.specs))
	}
	final := launcher.specs[2]
	if !final.Independent || !final.InternalOnly || final.ReportOnly || final.RunID != req.ID || final.ReviewBrief != worker.Metadata.Prompt {
		t.Fatalf("synthesis policy: %+v", final)
	}
}

func TestIndependentPanelDraftPromptsIncludeRequestedBrief(t *testing.T) {
	for _, primary := range []bool{false, true} {
		name := "supporting reviewer"
		if primary {
			name = "primary draft"
		}
		t.Run(name, func(t *testing.T) {
			const brief = "Compare cancellation behavior with .ao/attachments/attachment-1.md"
			prompt, _ := reviewTexts(LaunchSpec{Independent: true, ReportOnly: true, PrimaryDraft: primary, ReviewBrief: brief, WorkerID: "review-task", RunID: "run"})
			if strings.Count(prompt, brief) != 1 {
				t.Fatalf("requested brief missing or duplicated: %s", prompt)
			}
			if strings.Contains(prompt, "gh api --method POST") {
				t.Fatal("private draft authorized provider publication")
			}
		})
	}
}

func TestDisabledRequestedReviewCannotLaunch(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, false)
	_, err := (&Engine{}).TriggerWithOptions(t.Context(), "task", TriggerOptions{RequestedReview: &domain.ReviewRequest{ID: "request"}})
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "PR Review is temporarily disabled") {
		t.Fatalf("requested review: %v", err)
	}
}

package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

type panelLauncher struct {
	fakeLauncher
	stopped          []string
	destroyedHandles []string
}

func (l *panelLauncher) Spawn(_ context.Context, spec LaunchSpec) (LaunchResult, error) {
	l.specs = append(l.specs, spec)
	if l.spawnErr != nil {
		return LaunchResult{}, l.spawnErr
	}
	return LaunchResult{HandleID: reviewerSpecHandleID(spec), LaunchID: spec.LaunchID}, nil
}
func (l *panelLauncher) Destroy(ctx context.Context, handle string) error {
	l.destroyedHandles = append(l.destroyedHandles, handle)
	return l.fakeLauncher.Destroy(ctx, handle)
}

func (l *panelLauncher) Alive(context.Context, string, string) (bool, error) { return true, nil }
func (l *panelLauncher) Cancel(_ context.Context, handle string, _ domain.ReviewerHarness) error {
	l.stopped = append(l.stopped, handle)
	return nil
}

func panelFixture(t *testing.T, count int, options ...TriggerOptions) (*Engine, *sqlite.Store, *panelLauncher, TriggerResult) {
	t.Helper()
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	roster := make([]domain.ReviewerConfig, count)
	for i := range roster {
		roster[i] = domain.ReviewerConfig{Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: fmt.Sprintf("cheap-%d", i)}}
	}
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: roster}}, Launcher: launcher})
	opts := TriggerOptions{}
	if len(options) > 0 {
		opts = options[0]
	}
	result, err := e.TriggerWithOptions(t.Context(), worker.ID, opts)
	if err != nil {
		t.Fatal(err)
	}
	return e, st, launcher, result
}

func TestQueueChildReviewUsesSavedRosterIncludingEmpty(t *testing.T) {
	for _, count := range []int{0, 1} {
		t.Run(fmt.Sprintf("additional-%d", count), func(t *testing.T) {
			st := newSQLiteReviewStore(t)
			lead := liveWorker()
			lead.ClientRequestID = "work:queue-lead-item"
			seedReviewWorker(t, st, lead)
			if err := st.EnsureWorkQueue(t.Context(), lead.ProjectID, "lane", lead.CreatedAt); err != nil {
				t.Fatal(err)
			}
			roster := make([]domain.ReviewerConfig, count)
			for i := range roster {
				roster[i] = domain.ReviewerConfig{Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "saved-supporter"}}
			}
			item, err := st.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{
				ID: "item", ProjectID: lead.ProjectID, LaneID: "lane", Prompt: "Review the change", CreationHash: "item",
				Settings: domain.WorkQueueSettings{Lead: domain.RoleOverride{Harness: lead.Harness, AgentConfig: domain.AgentConfig{Model: "lead-model", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, AdditionalReviewers: roster}, CreatedAt: lead.CreatedAt,
			})
			if err != nil {
				t.Fatal(err)
			}
			item.LeadSessionID = lead.ID
			if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
				t.Fatal(err)
			}
			child := liveWorker()
			child.ID, child.TaskParentID = "", lead.ID
			child, err = st.CreateSession(t.Context(), child)
			if err != nil {
				t.Fatal(err)
			}
			child, found, err := st.GetSession(t.Context(), child.ID)
			if err != nil || !found || !child.WorkQueueOwned || child.ExecutionBlocked() {
				t.Fatalf("child ownership=%+v found=%v error=%v", child, found, err)
			}
			launcher := &panelLauncher{}
			// The owning work item's frozen roster takes precedence over project settings.
			e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "project-supporter"}}}}}, Launcher: launcher})
			result, err := e.TriggerWithOptions(t.Context(), child.ID, TriggerOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if !result.Created || result.Run.SessionID != child.ID || len(result.CreatedRuns) != count+1 || len(launcher.specs) != 1 {
				t.Fatalf("child review did not start: result=%+v launches=%d", result, len(launcher.specs))
			}
			spec := launcher.specs[0]
			if spec.ReportOnly != (count > 0) || count > 0 && spec.AgentConfig.Model != "saved-supporter" {
				t.Fatalf("child did not use saved roster: %+v", spec)
			}
		})
	}
}

func TestReviewPanelWaitsForAllReportsAndDispatchesOnceAfterRestart(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 2)
	if len(launcher.specs) != 2 {
		t.Fatalf("initial launches = %d", len(launcher.specs))
	}
	for _, spec := range launcher.specs {
		if !spec.ReportOnly {
			t.Fatal("main reviewer launched before reports")
		}
	}
	if launcher.specs[0].ReviewSessionID == launcher.specs[1].ReviewSessionID || reviewerSpecHandleID(launcher.specs[0]) == reviewerSpecHandleID(launcher.specs[1]) {
		t.Fatal("same-harness reviewers share identity")
	}
	runs, _ := st.ListReviewRunsBySession(t.Context(), "mer-1")
	var supporting []domain.ReviewRun
	for _, run := range runs {
		if run.ParentRunID != "" {
			supporting = append(supporting, run)
		}
	}
	if len(supporting) != 2 {
		t.Fatalf("supporting runs = %d: %+v", len(supporting), runs)
	}
	complete := func(run domain.ReviewRun) {
		t.Helper()
		if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictChangesRequested, "Check auth at main.go:42", "", false); err != nil {
			t.Fatal(err)
		}
	}
	complete(supporting[0])
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 2 {
		t.Fatal("main started with missing report")
	}
	// A fresh engine recovers all panel intent from durable storage.
	e = New(Deps{Store: st, Sessions: e.sessions, PRs: e.prs, Projects: fakeProjects{}, Launcher: launcher})
	complete(supporting[1])
	for range 2 {
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(launcher.specs) != 3 {
		t.Fatalf("main launches = %d", len(launcher.specs)-2)
	}
	final := launcher.specs[2]
	if final.ReportOnly || len(final.SupportingReports) != 2 || final.RunID != result.Run.ID {
		t.Fatalf("final spec = %+v", final)
	}
	prompt, _ := reviewTexts(final)
	if !strings.Contains(prompt, "cross-check EVERY") || !strings.Contains(prompt, "main.go:42") {
		t.Fatal("synthesis prompt missing reports or validation instructions")
	}
}

func TestReviewPanelFailuresAndCancellationNeverStartMain(t *testing.T) {
	for _, status := range []domain.ReviewRunStatus{domain.ReviewRunFailed, domain.ReviewRunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			e, st, launcher, result := panelFixture(t, 1)
			runs, _ := st.ListReviewRunsBySession(t.Context(), "mer-1")
			for _, run := range runs {
				if run.ParentRunID != "" {
					_, _ = st.UpdateReviewRunResult(t.Context(), run.ID, status, domain.VerdictNone, "unavailable", "", false)
				}
			}
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			main, _, _ := st.GetReviewRun(t.Context(), result.Run.ID)
			if main.Status != domain.ReviewRunFailed || len(launcher.specs) != 1 {
				t.Fatalf("main = %+v; launches=%d", main, len(launcher.specs))
			}
		})
	}
	t.Run("cancel every same-harness reviewer and pending main", func(t *testing.T) {
		e, st, launcher, _ := panelFixture(t, 2)
		if _, err := e.Cancel(t.Context(), "mer-1"); err != nil {
			t.Fatal(err)
		}
		if len(launcher.stopped) != 2 {
			t.Fatalf("stopped = %v", launcher.stopped)
		}
		runs, _ := st.ListRunningReviewRunsBySession(t.Context(), "mer-1")
		if len(runs) != 0 {
			t.Fatalf("running after cancel: %+v", runs)
		}
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(launcher.specs) != 2 {
			t.Fatal("cancelled panel started main")
		}
	})
}

func TestSupportingReviewCannotChangePlannerReadiness(t *testing.T) {
	report := domain.ReviewRun{ID: "report", ParentRunID: "main", PRURL: prAt("sha1").prs[0].URL, TargetSHA: "sha1", Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved}
	states := Plan(prAt("sha1").prs, []domain.ReviewRun{report})
	if states[0].Status != ReviewStateNeedsReview {
		t.Fatalf("supporting approval changed readiness: %+v", states)
	}
	prompt, system := reviewTexts(LaunchSpec{ReportOnly: true, WorkerID: "worker", RunID: "report"})
	if strings.Contains(prompt, "gh api") || !strings.Contains(system, "Never post provider reviews") {
		t.Fatal("supporting prompt permits publication")
	}
}

func TestReviewPanelFreezesMainUntilCancelled(t *testing.T) {
	e, _, launcher, _ := panelFixture(t, 2)
	_, err := e.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{Config: domain.AgentConfig{Model: "replacement"}})
	if !errors.Is(err, ErrReviewAlreadyRunning) {
		t.Fatalf("error = %v", err)
	}
	if len(launcher.specs) != 2 {
		t.Fatal("replacement bypassed supporting reports")
	}
}

func TestReviewPanelDefersTargetedManualTriggerUntilMainIsFree(t *testing.T) {
	for _, phase := range []string{"supporting", "main"} {
		t.Run(phase, func(t *testing.T) {
			st := newSQLiteReviewStore(t)
			worker := liveWorker()
			seedReviewWorker(t, st, worker)
			prs := prAt("sha1")
			prs.prs = append(prs.prs, domain.PullRequest{URL: "https://github.com/o/r/pull/2", Number: 2, HeadSHA: "sha2"})
			launcher := &panelLauncher{}
			e := New(Deps{Store: st, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prs, Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}}, Launcher: launcher})
			first, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{PRURL: prs.prs[0].URL})
			if err != nil {
				t.Fatal(err)
			}
			completeReports := func() {
				t.Helper()
				for _, run := range first.CreatedRuns {
					if run.ParentRunID != "" {
						if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "checked", "", false); err != nil {
							t.Fatal(err)
						}
					}
				}
				if err := e.ReconcileReviewPanels(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "main" {
				completeReports()
			}
			before, _, err := st.GetReviewBySessionAndHarness(t.Context(), worker.ID, first.Run.Harness)
			if err != nil {
				t.Fatal(err)
			}
			launches := len(launcher.specs)
			destroyed := len(launcher.destroyedHandles)
			second, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{PRURL: prs.prs[1].URL})
			if err != nil {
				t.Fatal(err)
			}
			if second.Created || second.Run.ID != first.Run.ID || len(launcher.specs) != launches {
				t.Fatalf("targeted trigger replaced active panel: created=%v run=%s launches=%d", second.Created, second.Run.ID, len(launcher.specs))
			}
			for _, handle := range launcher.destroyedHandles[destroyed:] {
				if handle == before.ReviewerHandleID {
					t.Fatal("targeted trigger destroyed the active main reviewer")
				}
			}
			after, _, err := st.GetReviewBySessionAndHarness(t.Context(), worker.ID, first.Run.Harness)
			if err != nil {
				t.Fatal(err)
			}
			if before.ReviewerHandleID != after.ReviewerHandleID || before.ReviewerLaunchID != after.ReviewerLaunchID || before.ReviewerActivityState != after.ReviewerActivityState {
				t.Fatalf("active main surface changed: before=%+v after=%+v", before, after)
			}
			runs, err := st.ListReviewRunsBySession(t.Context(), worker.ID)
			if err != nil || len(runs) != len(first.CreatedRuns) {
				t.Fatalf("deferred PR created runs: %+v; error=%v", runs, err)
			}
			if phase == "supporting" {
				completeReports()
			}
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			main, _, err := st.GetReviewRun(t.Context(), first.Run.ID)
			if err != nil || main.Status != domain.ReviewRunRunning || !main.PanelDispatched || len(launcher.specs) != 2 {
				t.Fatalf("first panel interrupted: main=%+v launches=%d error=%v", main, len(launcher.specs), err)
			}
			if _, err := st.UpdateReviewRunResult(t.Context(), main.ID, domain.ReviewRunComplete, domain.VerdictApproved, "verified", "", false); err != nil {
				t.Fatal(err)
			}
			second, err = e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{PRURL: prs.prs[1].URL})
			if err != nil || !second.Created || second.Run.PRURL != prs.prs[1].URL || len(launcher.specs) != 3 {
				t.Fatalf("next panel could not start after completion: result=%+v launches=%d error=%v", second, len(launcher.specs), err)
			}
		})
	}
}

func TestReviewPanelRejectsChangedHead(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	runs, _ := st.ListReviewRunsBySession(t.Context(), "mer-1")
	for _, run := range runs {
		if run.ParentRunID != "" {
			_, _ = st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "checked", "", false)
		}
	}
	e.prs = prAt("new-head")
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	main, _, _ := st.GetReviewRun(t.Context(), result.Run.ID)
	if main.Status != domain.ReviewRunFailed || len(launcher.specs) != 1 {
		t.Fatalf("main=%+v launches=%d", main, len(launcher.specs))
	}
}

func TestReviewPanelRecoversInterruptedMainDispatch(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	if claimed, err := st.ClaimReviewPanel(t.Context(), result.Run.ID); err != nil || !claimed {
		t.Fatalf("claim=%v error=%v", claimed, err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	main, _, _ := st.GetReviewRun(t.Context(), result.Run.ID)
	if main.Status != domain.ReviewRunFailed || len(launcher.specs) != 1 {
		t.Fatalf("interrupted main = %+v", main)
	}
}

func TestReviewPanelUsesExistingTriggerSources(t *testing.T) {
	for _, source := range []domain.ReviewTriggerSource{domain.ReviewTriggerManual, domain.ReviewTriggerAgent, domain.ReviewTriggerAuto} {
		t.Run(string(source), func(t *testing.T) {
			_, st, launcher, _ := panelFixture(t, 1, TriggerOptions{Source: source})
			if len(launcher.specs) != 1 || !launcher.specs[0].ReportOnly {
				t.Fatal("trigger bypassed supporting review")
			}
			runs, err := st.ListReviewRunsBySession(t.Context(), "mer-1")
			if err != nil {
				t.Fatal(err)
			}
			for _, run := range runs {
				if run.TriggerSource != source {
					t.Fatalf("source=%s", run.TriggerSource)
				}
			}
		})
	}
}

func TestReviewPanelWaitsForEveryPRInTheQueue(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	prs := prAt("sha1")
	prs.prs = append(prs.prs, domain.PullRequest{URL: "https://github.com/o/r/pull/2", Number: 2, HeadSHA: "sha2"})
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prs, Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}}, Launcher: launcher})
	if _, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 1 || len(launcher.specs[0].ReviewQueue) != 2 {
		t.Fatal("supporting queue lost a PR")
	}
	tasks := launcher.specs[0].ReviewQueue
	for i, task := range tasks {
		if _, err := st.UpdateReviewRunResult(t.Context(), task.RunID, domain.ReviewRunComplete, domain.VerdictApproved, "checked", "", false); err != nil {
			t.Fatal(err)
		}
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
		if i == 0 && len(launcher.specs) != 1 {
			t.Fatal("main started after only one PR report")
		}
	}
	if len(launcher.specs) != 2 || len(launcher.specs[1].ReviewQueue) != 2 || len(launcher.specs[1].SupportingReports) != 2 {
		t.Fatal("main did not receive the complete PR queue and reports")
	}
}

func TestPanelCancellationPreservesLegacyReviewerMapping(t *testing.T) {
	st := &fakeStore{review: &domain.Review{ID: "legacy", SessionID: "mer-1", Harness: domain.ReviewerClaudeCode, ReviewerHandleID: "legacy-pane"}, runs: []domain.ReviewRun{{ID: "legacy-run", SessionID: "mer-1", Status: domain.ReviewRunRunning}}}
	launcher := &fakeLauncher{}
	e := newEngineForTest(st, fakeSessions{rec: liveWorker(), ok: true}, prAt("sha1"), fakeProjects{}, launcher)
	if _, err := e.Cancel(t.Context(), "mer-1"); err != nil {
		t.Fatal(err)
	}
	if !launcher.cancelled || launcher.cancelledHandle != "legacy-pane" {
		t.Fatal("legacy reviewer was not interrupted")
	}
}

func TestReviewPanelRetiresSupportingRuntimesAndKeepsTheirReports(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	runs, _ := st.ListReviewRunsBySession(t.Context(), "mer-1")
	var report domain.ReviewRun
	for _, run := range runs {
		if run.ParentRunID != "" {
			report = run
		}
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), report.ID, domain.ReviewRunComplete, domain.VerdictApproved, "saved internal report", "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), result.Run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "verified", "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, _ := st.ListReviewsBySession(t.Context(), "mer-1")
	for _, row := range rows {
		if row.ID == report.ReviewID && (!row.IsArchived || row.ReviewerHandleID != "") {
			t.Fatal("supporting runtime remains live")
		}
		if row.Slot == "" && row.IsArchived {
			t.Fatal("main reviewer was retired")
		}
	}
	saved, found, err := st.GetReviewRun(t.Context(), report.ID)
	if err != nil || !found || saved.Body != "saved internal report" || !launcher.destroyed {
		t.Fatalf("report=%+v found=%v err=%v", saved, found, err)
	}
}

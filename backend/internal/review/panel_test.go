package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

type panelLauncher struct {
	mu sync.Mutex
	fakeLauncher
	stopped          []string
	destroyedHandles []string
}

func (l *panelLauncher) Reusable(domain.ReviewerHarness) bool { return true }

func (l *panelLauncher) Preflight(context.Context, domain.ReviewerHarness, string, ...domain.ReviewerInterfaceMode) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.preflightErr
}

func (l *panelLauncher) Spawn(_ context.Context, spec LaunchSpec) (LaunchResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.specs = append(l.specs, spec)
	if l.spawnErr != nil {
		return LaunchResult{}, l.spawnErr
	}
	return LaunchResult{HandleID: reviewerSpecHandleID(spec), LaunchID: spec.LaunchID}, nil
}
func (l *panelLauncher) Destroy(ctx context.Context, handle string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.destroyedHandles = append(l.destroyedHandles, handle)
	return l.fakeLauncher.Destroy(ctx, handle)
}

func (l *panelLauncher) Alive(context.Context, string, string) (bool, error) { return true, nil }
func (l *panelLauncher) Cancel(_ context.Context, handle string, _ domain.ReviewerHarness) error {
	l.stopped = append(l.stopped, handle)
	return nil
}

func panelFixture(t *testing.T, count int, options ...TriggerOptions) (*Engine, *sqlite.Store, *panelLauncher, TriggerResult) {
	return panelHarnessFixture(t, count, domain.ReviewerClaudeCode, options...)
}

func panelHarnessFixture(t *testing.T, count int, harness domain.ReviewerHarness, options ...TriggerOptions) (*Engine, *sqlite.Store, *panelLauncher, TriggerResult) {
	t.Helper()
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	roster := make([]domain.ReviewerConfig, count)
	for i := range roster {
		roster[i] = domain.ReviewerConfig{Harness: harness, AgentConfig: domain.AgentConfig{Model: fmt.Sprintf("cheap-%d", i)}}
	}
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: roster}}, Launcher: launcher})
	opts := TriggerOptions{}
	if len(options) > 0 {
		opts = options[0]
	}
	launcher.interfaceMode = opts.InterfaceMode
	result, err := e.triggerBatch(t.Context(), worker.ID, opts)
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
			if !result.Created || result.Run.SessionID != child.ID || len(result.CreatedRuns) != count+1+count || len(launcher.specs) != count+1 {
				t.Fatalf("child review did not start: result=%+v launches=%d", result, len(launcher.specs))
			}
			spec := launcher.specs[0]
			for _, candidate := range launcher.specs {
				if candidate.ReportOnly && !candidate.PrimaryDraft {
					spec = candidate
				}
			}
			if spec.ReportOnly != (count > 0) || count > 0 && spec.AgentConfig.Model != "saved-supporter" {
				t.Fatalf("child did not use saved roster: %+v", spec)
			}
		})
	}
}

func TestReviewPanelWaitsForAllReportsAndDispatchesOnceAfterRestart(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 2)
	if len(launcher.specs) != 3 {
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
	if len(supporting) != 3 {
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
	if len(launcher.specs) != 3 {
		t.Fatal("main started with missing report")
	}
	// A fresh engine recovers all panel intent from durable storage.
	e = New(Deps{Store: st, Sessions: e.sessions, PRs: e.prs, Projects: fakeProjects{}, Launcher: launcher})
	complete(supporting[1])
	complete(supporting[2])
	for range 2 {
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if len(launcher.specs) != 4 {
		t.Fatalf("main launches = %d", len(launcher.specs)-2)
	}
	final := launcher.specs[3]
	if !launcher.notified || final.ReviewSessionID != result.Run.ReviewID || launcher.gotHandle == "" {
		t.Fatal("synthesis did not continue the primary reviewer")
	}
	if final.ReportOnly || len(final.SupportingReports) != 3 || final.RunID != result.Run.ID {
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
			if main.Status != domain.ReviewRunFailed || len(launcher.specs) != 2 {
				t.Fatalf("main = %+v; launches=%d", main, len(launcher.specs))
			}
			for _, want := range []string{"cannot synthesize", "unavailable", "normal review control", "internal drafts"} {
				if !strings.Contains(main.Body, want) {
					t.Errorf("failure missing %q: %s", want, main.Body)
				}
			}
		})
	}
	t.Run("cancel every same-harness reviewer and pending main", func(t *testing.T) {
		e, st, launcher, _ := panelFixture(t, 2)
		if _, err := e.Cancel(t.Context(), "mer-1"); err != nil {
			t.Fatal(err)
		}
		if len(launcher.stopped) != 3 {
			t.Fatalf("stopped = %v", launcher.stopped)
		}
		runs, _ := st.ListRunningReviewRunsBySession(t.Context(), "mer-1")
		if len(runs) != 0 {
			t.Fatalf("running after cancel: %+v", runs)
		}
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(launcher.specs) != 3 {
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
	if len(launcher.specs) != 3 {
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
			if err != nil || main.Status != domain.ReviewRunRunning || !main.PanelDispatched || len(launcher.specs) != 3 {
				t.Fatalf("first panel interrupted: main=%+v launches=%d error=%v", main, len(launcher.specs), err)
			}
			if _, err := st.UpdateReviewRunResult(t.Context(), main.ID, domain.ReviewRunComplete, domain.VerdictApproved, "verified", "", false); err != nil {
				t.Fatal(err)
			}
			second, err = e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{PRURL: prs.prs[1].URL})
			if err != nil || !second.Created || second.Run.PRURL != prs.prs[1].URL || len(launcher.specs) != 5 {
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
	if main.Status != domain.ReviewRunFailed || len(launcher.specs) != 2 {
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
	if main.Status != domain.ReviewRunFailed || len(launcher.specs) != 2 {
		t.Fatalf("interrupted main = %+v", main)
	}
}

func TestReviewPanelUsesExistingTriggerSources(t *testing.T) {
	for _, source := range []domain.ReviewTriggerSource{domain.ReviewTriggerManual, domain.ReviewTriggerAgent, domain.ReviewTriggerAuto} {
		t.Run(string(source), func(t *testing.T) {
			_, st, launcher, _ := panelFixture(t, 1, TriggerOptions{Source: source})
			if len(launcher.specs) != 2 || !launcher.specs[0].ReportOnly {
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
	if len(launcher.specs) != 2 || len(launcher.specs[0].ReviewQueue) != 2 {
		t.Fatal("supporting queue lost a PR")
	}
	tasks := append(launcher.specs[0].ReviewQueue, launcher.specs[1].ReviewQueue...)
	for i, task := range tasks {
		if _, err := st.UpdateReviewRunResult(t.Context(), task.RunID, domain.ReviewRunComplete, domain.VerdictApproved, "checked", "", false); err != nil {
			t.Fatal(err)
		}
		if err := e.ReconcileReviewPanels(t.Context()); err != nil {
			t.Fatal(err)
		}
		if i < len(tasks)-1 && len(launcher.specs) != 2 {
			t.Fatal("main started after only one PR report")
		}
	}
	if len(launcher.specs) != 3 || len(launcher.specs[2].ReviewQueue) != 2 || len(launcher.specs[2].SupportingReports) != 4 {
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
		if run.ParentRunID != "" && run.ReviewID != result.Run.ReviewID {
			report = run
		}
	}
	rows, _ := st.ListReviewsBySession(t.Context(), "mer-1")
	for _, row := range rows {
		if row.ID == report.ReviewID {
			row.InterfaceMode, row.ProviderConversationID = domain.ReviewerInterfaceChat, "saved-native"
			if err := st.UpsertReview(t.Context(), row); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, run := range runs {
		if run.ParentRunID != "" && run.ID != report.ID {
			if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "primary draft", "", false); err != nil {
				t.Fatal(err)
			}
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
	rows, _ = st.ListReviewsBySession(t.Context(), "mer-1")
	for _, row := range rows {
		if row.ID == report.ReviewID && (!row.IsArchived || row.ReviewerHandleID != "") {
			t.Fatal("supporting runtime remains live")
		}
		if row.Slot == "" && row.IsArchived {
			t.Fatal("main reviewer was retired")
		}
	}
	listed, err := e.List(t.Context(), "mer-1")
	if err != nil {
		t.Fatal(err)
	}
	visible := false
	for _, surface := range listed.ActiveReviewers {
		if surface.ReviewID == report.ReviewID {
			visible = true
		}
	}
	if !visible {
		t.Fatal("completed supporting Chat disappeared from task tabs")
	}
	saved, found, err := st.GetReviewRun(t.Context(), report.ID)
	if err != nil || !found || saved.Body != "saved internal report" || !launcher.destroyed {
		t.Fatalf("report=%+v found=%v err=%v", saved, found, err)
	}
	if err := e.ArchiveReviewer(t.Context(), "mer-1"); err != nil {
		t.Fatal(err)
	}
	listed, err = e.List(t.Context(), "mer-1")
	if err != nil || len(listed.ActiveReviewers) != 0 || listed.ReviewerSurface.ReviewID != "" {
		t.Fatalf("explicit archive still exposes reviewer tabs: %+v, %v", listed, err)
	}
	// A fresh daemon must keep the explicit archive while preserving the reports.
	next := New(Deps{Store: st, Sessions: fakeSessions{rec: liveWorker(), ok: true}, PRs: prAt("sha1"), Projects: fakeProjects{}, Launcher: &panelLauncher{}})
	if err := next.RecoverChatReviewers(t.Context()); err != nil {
		t.Fatal(err)
	}
	listed, err = next.List(t.Context(), "mer-1")
	if err != nil || len(listed.ActiveReviewers) != 0 || listed.ReviewerSurface.ReviewID != "" {
		t.Fatalf("recovery exposes archived reviewer tabs: %+v, %v", listed, err)
	}
	saved, found, err = st.GetReviewRun(t.Context(), report.ID)
	if err != nil || !found || saved.Body != "saved internal report" || saved.Status != domain.ReviewRunComplete {
		t.Fatalf("archive changed the supporting report: %+v found=%v err=%v", saved, found, err)
	}
}

func TestReviewPanelRetainsMultiPRChatsForEitherRootOrder(t *testing.T) {
	for _, canonicalFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("canonical-first-%t", canonicalFirst), func(t *testing.T) {
			worker := liveWorker()
			worker.ReviewerHarness = domain.ReviewerClaudeCode
			primary := domain.Review{ID: "primary", SessionID: worker.ID, Harness: worker.ReviewerHarness, ReviewerHandleID: "primary-pane"}
			support := domain.Review{ID: "support", SessionID: worker.ID, Harness: domain.ReviewerCodex, Slot: "support-slot", InterfaceMode: domain.ReviewerInterfaceChat, ProviderConversationID: "saved-native", IsArchived: true, ReviewerActivityState: domain.ActivityExited}
			prs := prAt("sha1")
			prs.prs = append(prs.prs, domain.PullRequest{URL: "https://github.com/o/r/pull/2", Number: 2, HeadSHA: "sha2"})
			encoded, err := json.Marshal(panelSnapshot{Main: LaunchSpec{RunID: "root-1", ReviewSessionID: primary.ID, BatchID: "panel-batch"}, ExpectedReports: 4, Parallel: true, SynthesisSent: true})
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			var roots, reports []domain.ReviewRun
			for i, pr := range prs.prs {
				roots = append(roots, domain.ReviewRun{ID: fmt.Sprintf("root-%d", i+1), ReviewID: primary.ID, SessionID: worker.ID, Harness: primary.Harness, BatchID: "panel-batch", PRURL: pr.URL, TargetSHA: pr.HeadSHA, PanelSnapshot: string(encoded), PanelDispatched: true, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved, CreatedAt: now})
				reports = append(reports, domain.ReviewRun{ID: fmt.Sprintf("report-%d", i+1), ReviewID: support.ID, SessionID: worker.ID, Harness: support.Harness, BatchID: "support-batch", PRURL: pr.URL, TargetSHA: pr.HeadSHA, ParentRunID: "root-1", Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved, Body: "saved supporting report", CreatedAt: now})
				reports = append(reports, domain.ReviewRun{ID: fmt.Sprintf("draft-%d", i+1), ReviewID: primary.ID, SessionID: worker.ID, Harness: primary.Harness, BatchID: "draft-batch", PRURL: pr.URL, TargetSHA: pr.HeadSHA, ParentRunID: "root-1", Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved, Body: "saved primary draft", CreatedAt: now})
			}
			if !canonicalFirst {
				roots[0], roots[1] = roots[1], roots[0]
			}
			store := &fakeStore{reviews: map[domain.ReviewerHarness]domain.Review{primary.Harness: primary, support.Harness: support}, runs: append(roots, reports...)}
			engine := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prs, fakeProjects{}, &fakeLauncher{})
			listed, err := engine.List(t.Context(), worker.ID)
			if err != nil {
				t.Fatal(err)
			}
			visible := false
			for _, surface := range listed.ActiveReviewers {
				if surface.ReviewID == support.ID {
					visible = true
				}
			}
			if !visible {
				t.Fatal("completed multi-PR supporting Chat disappeared from task tabs")
			}
			if err := engine.ArchiveReviewer(t.Context(), worker.ID); err != nil {
				t.Fatal(err)
			}
			listed, err = engine.List(t.Context(), worker.ID)
			if err != nil || len(listed.ActiveReviewers) != 0 || listed.ReviewerSurface.ReviewID != "" {
				t.Fatalf("explicit archive still exposes multi-PR reviewer tabs: %+v, %v", listed, err)
			}
		})
	}
}

type simultaneousPanelLauncher struct {
	panelLauncher
	started chan LaunchSpec
	release chan struct{}
}

func (l *simultaneousPanelLauncher) Spawn(ctx context.Context, spec LaunchSpec) (LaunchResult, error) {
	l.started <- spec
	select {
	case <-l.release:
	case <-ctx.Done():
		return LaunchResult{}, ctx.Err()
	}
	return l.panelLauncher.Spawn(ctx, spec)
}

func TestReviewPanelStartsPrimaryAndSupportingReviewersConcurrently(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	launcher := &simultaneousPanelLauncher{started: make(chan LaunchSpec, 3), release: make(chan struct{})}
	e := New(Deps{Store: st, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}, {Harness: domain.ReviewerCodex}}}}, Launcher: launcher})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := e.TriggerWithOptions(ctx, worker.ID, TriggerOptions{}); done <- err }()
	primary := 0
	identities := map[string]bool{}
	for range 3 {
		select {
		case spec := <-launcher.started:
			if !spec.ReportOnly {
				t.Fatal("a reviewer can publish before the barrier")
			}
			if spec.PrimaryDraft {
				primary++
			}
			identities[spec.ReviewSessionID] = true
		case <-ctx.Done():
			t.Fatal("reviewer startup waited for another launch")
		}
	}
	close(launcher.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if primary != 1 || len(identities) != 3 {
		t.Fatalf("primary=%d identities=%v", primary, identities)
	}
}

func TestPrimaryDraftPromptExplainsWaitingAndFinalSynthesis(t *testing.T) {
	prompt, system := reviewTexts(LaunchSpec{ReportOnly: true, PrimaryDraft: true, WorkerID: "worker"})
	for _, expected := range []string{"starting alongside you", "waiting for the additional reports", "same conversation", "Do not wait or poll"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("missing primary phase instruction %q", expected)
		}
	}
	if !strings.Contains(system, "subsequent explicit synthesis task") {
		t.Fatal("primary cannot transition to synthesis")
	}
	prompt, _ = reviewTexts(LaunchSpec{SupportingReports: []domain.ReviewRun{{Body: "private draft"}}})
	for _, expected := range []string{"received the reports", "Compare your draft", "accepted, rejected or combined", "cross-check EVERY"} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("missing synthesis instruction %q", expected)
		}
	}
}

func TestPrimaryDraftWaitsForSupportingReportsBeforeSynthesis(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	runs, err := st.ListReviewRunsBySession(t.Context(), "mer-1")
	if err != nil {
		t.Fatal(err)
	}
	var support domain.ReviewRun
	for _, run := range runs {
		if run.ParentRunID == "" {
			continue
		}
		if run.ReviewID != result.Run.ReviewID {
			support = run
			continue
		}
		if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "primary independent draft", "", false); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if launcher.notified {
		t.Fatal("primary synthesized before the additional report arrived")
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), support.ID, domain.ReviewRunComplete, domain.VerdictApproved, "additional evidence", "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !launcher.notified || len(launcher.gotSpec.SupportingReports) != 2 {
		t.Fatal("primary did not receive its draft and the additional report")
	}
	main, _, err := st.GetReviewRun(t.Context(), result.Run.ID)
	if err != nil || main.Status != domain.ReviewRunRunning || main.Verdict != domain.VerdictNone {
		t.Fatalf("draft changed readiness: %+v error=%v", main, err)
	}
}

func TestSavedSequentialPanelKeepsItsOriginalBarrier(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	primary := domain.Review{ID: "primary", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerClaudeCode, InterfaceMode: domain.ReviewerInterfaceTUI}
	if err := st.UpsertReview(t.Context(), primary); err != nil {
		t.Fatal(err)
	}
	main := domain.ReviewRun{ID: "main", ReviewID: primary.ID, SessionID: worker.ID, BatchID: "batch", Harness: primary.Harness, PRURL: prAt("sha1").prs[0].URL, TargetSHA: "sha1", Status: domain.ReviewRunRunning}
	if err := st.InsertReviewRun(t.Context(), main); err != nil {
		t.Fatal(err)
	}
	member := domain.Review{ID: "support", SessionID: worker.ID, ProjectID: worker.ProjectID, Harness: domain.ReviewerCodex, Slot: "member", ReviewerHandleID: "member-pane", InterfaceMode: domain.ReviewerInterfaceTUI}
	report := domain.ReviewRun{ID: "report", ReviewID: member.ID, SessionID: worker.ID, BatchID: "support-batch", ParentRunID: main.ID, Harness: member.Harness, PRURL: main.PRURL, TargetSHA: main.TargetSHA, Status: domain.ReviewRunRunning}
	spec := reviewLaunchSpec(worker, primary.Harness, domain.AgentConfig{}, main, reviewQueue([]domain.ReviewRun{main}), "", "launch")
	spec.InterfaceMode = domain.ReviewerInterfaceTUI
	snapshot, err := json.Marshal(panelSnapshot{Main: spec, ExpectedReports: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.CreateReviewPanel(t.Context(), []string{main.ID}, string(snapshot), []domain.Review{member}, []domain.ReviewRun{report}); err != nil {
		t.Fatal(err)
	}
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prAt("sha1"), Launcher: launcher})
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 0 {
		t.Fatal("legacy primary started before its reports")
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), report.ID, domain.ReviewRunComplete, domain.VerdictApproved, "legacy report", "", false); err != nil {
		t.Fatal(err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 1 || launcher.specs[0].ReportOnly || len(launcher.specs[0].SupportingReports) != 1 {
		t.Fatal("legacy panel did not launch its original final review")
	}
}

type fixedContextPanelLauncher struct{ *panelLauncher }

func (*fixedContextPanelLauncher) Reusable(domain.ReviewerHarness) bool { return false }

func TestLaunchOnlyPrimaryUsesFreshGenerationForSynthesis(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	var draft LaunchSpec
	for _, spec := range launcher.specs {
		if spec.PrimaryDraft {
			draft = spec
		}
	}
	for _, run := range result.CreatedRuns {
		if run.ParentRunID == "" {
			continue
		}
		if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "private report", "", false); err != nil {
			t.Fatal(err)
		}
	}
	e.launcher = &fixedContextPanelLauncher{launcher}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 3 {
		t.Fatalf("launches=%d", len(launcher.specs))
	}
	final := launcher.specs[2]
	if final.ReportOnly || final.LaunchID == draft.LaunchID || final.ReviewSessionID != draft.ReviewSessionID || len(final.SupportingReports) != 2 {
		t.Fatalf("synthesis lost its launch fence or reports: %+v", final)
	}
	row, found, err := st.GetReviewByID(t.Context(), result.Run.ReviewID)
	if err != nil || !found || row.ReviewerLaunchID != final.LaunchID {
		t.Fatalf("row=%+v found=%v error=%v", row, found, err)
	}
}

func TestPrimaryLaunchFailureKeepsItsNotificationSetting(t *testing.T) {
	e, st, _, result := panelFixture(t, 1)
	row, found, err := st.GetReviewByID(t.Context(), result.Run.ReviewID)
	if err != nil || !found {
		t.Fatalf("primary identity: found=%v error=%v", found, err)
	}
	row.ReviewerHandleID = ""
	if err := st.UpsertReview(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	run, _, err := st.GetReviewRun(t.Context(), result.Run.ID)
	if err != nil || run.Status != domain.ReviewRunFailed || !run.AutoInjectReview {
		t.Fatalf("primary launch failure lost its notification policy: %+v error=%v", run, err)
	}
}

// A cold provider restore follows the Chat service's orphan cleanup path; a
// surviving provider host reattaches without discarding its in-flight turn.
type recoveringPanelLauncher struct {
	*panelLauncher
	store         *sqlite.Store
	liveReconnect bool
	restored      bool
}

func (*recoveringPanelLauncher) InterfaceMode(domain.ReviewerHarness) domain.ReviewerInterfaceMode {
	return domain.ReviewerInterfaceChat
}

func (l *recoveringPanelLauncher) Alive(context.Context, string, string) (bool, error) {
	return l.restored, nil
}

func (l *recoveringPanelLauncher) RestoreTerminal(ctx context.Context, spec LaunchSpec) (LaunchResult, error) {
	if !l.liveReconnect {
		row, _, err := l.store.GetReviewByID(ctx, spec.ReviewSessionID)
		if err != nil {
			return LaunchResult{}, err
		}
		conversation, err := l.store.ConversationForReview(ctx, row.ID)
		if err != nil {
			return LaunchResult{}, err
		}
		if _, err := l.store.AbandonOwnedReviewControllerWork(ctx, row.ID, conversation.ID, row.ControllerGeneration, time.Now().UTC()); err != nil {
			return LaunchResult{}, err
		}
	}
	l.restored = true
	return LaunchResult{HandleID: reviewerChatHandlePrefix + spec.ReviewSessionID, LaunchID: spec.LaunchID, AgentSessionID: spec.AgentSessionID}, nil
}

func TestReviewPanelRecoveryWithUnsubmittedPrimaryDraft(t *testing.T) {
	for _, reconnect := range []bool{false, true} {
		name := "cold provider fails the abandoned draft"
		if reconnect {
			name = "surviving provider continues its draft"
		}
		t.Run(name, func(t *testing.T) {
			original, st, initial, result := panelFixture(t, 1, TriggerOptions{InterfaceMode: domain.ReviewerInterfaceChat})
			worker, _, _ := original.sessions.GetSession(t.Context(), result.Run.SessionID)
			now := time.Now().UTC()
			conversation, err := st.CreateReviewConversation(t.Context(), "primary-recovery-conversation", result.Run.ReviewID, worker.ProjectID, worker.ID, now)
			if err != nil {
				t.Fatal(err)
			}
			if ok, err := st.ClaimReviewChatController(t.Context(), result.Run.ReviewID, "provider-before-restart", "old-generation", now); err != nil || !ok {
				t.Fatalf("claim=%v error=%v", ok, err)
			}
			var draft, support domain.ReviewRun
			for _, run := range result.CreatedRuns {
				if run.ParentRunID == "" {
					continue
				}
				if run.ReviewID == result.Run.ReviewID {
					draft = run
					continue
				}
				support = run
				if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "supporting evidence", "", false); err != nil {
					t.Fatal(err)
				}
			}
			if ok, err := st.AppendReviewUserMessage(t.Context(), conversation.ID, worker.ID, result.Run.ReviewID, "old-generation", domain.ConversationMessage{ID: "primary-draft-message", ClientMessageID: BatchMessageID(draft.BatchID), Origin: domain.MessageOriginDaemon, Text: "Inspect independently and submit your private draft"}, "primary-draft-turn", now); err != nil || !ok {
				t.Fatalf("append=%v error=%v", ok, err)
			}
			if err := st.BindTurnToProvider(t.Context(), "primary-draft-turn", "old-provider-turn", now); err != nil {
				t.Fatal(err)
			}

			launcher := &recoveringPanelLauncher{panelLauncher: initial, store: st, liveReconnect: reconnect}
			next := New(Deps{Store: st, Sessions: original.sessions, PRs: original.prs, Projects: original.projects, Launcher: launcher})
			if err := next.RecoverChatReviewers(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !launcher.restored {
				t.Fatal("primary controller was not restored")
			}
			if err := next.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			primary, _, err := st.GetReviewRun(t.Context(), result.Run.ID)
			if err != nil {
				t.Fatal(err)
			}
			savedDraft, _, err := st.GetReviewRun(t.Context(), draft.ID)
			if err != nil {
				t.Fatal(err)
			}
			savedSupport, _, err := st.GetReviewRun(t.Context(), support.ID)
			if err != nil || savedSupport.Status != domain.ReviewRunComplete || savedSupport.Body != "supporting evidence" {
				t.Fatalf("supporting report changed: %+v error=%v", savedSupport, err)
			}
			if launcher.notified {
				t.Fatal("recovery dispatched synthesis without a completed primary draft")
			}
			if !reconnect {
				if primary.Status != domain.ReviewRunFailed || savedDraft.Status != domain.ReviewRunFailed || primary.PanelDispatched || primary.Verdict != domain.VerdictNone {
					t.Fatalf("cold restore left the panel waiting: primary=%+v draft=%+v", primary, savedDraft)
				}
				if !strings.Contains(primary.Body, "rerun") {
					t.Fatalf("missing rerun explanation: %q", primary.Body)
				}
				return
			}
			if primary.Status != domain.ReviewRunRunning || savedDraft.Status != domain.ReviewRunRunning {
				t.Fatalf("live reattachment discarded recoverable work: primary=%+v draft=%+v", primary, savedDraft)
			}
			if _, err := st.UpdateReviewRunResult(t.Context(), draft.ID, domain.ReviewRunComplete, domain.VerdictApproved, "recovered primary draft", "", false); err != nil {
				t.Fatal(err)
			}
			if err := next.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !launcher.notified || launcher.gotSpec.ReviewSessionID != result.Run.ReviewID || len(launcher.gotSpec.SupportingReports) != 2 {
				t.Fatal("reattached primary did not receive the complete synthesis")
			}
		})
	}
}

type failingPanelStopLauncher struct {
	*panelLauncher
	failedHandle string
	stopErr      error
	attempts     []string
	stopped      map[string]bool
}

func (l *failingPanelStopLauncher) Destroy(_ context.Context, handle string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts = append(l.attempts, handle)
	if handle == l.failedHandle && l.stopErr != nil {
		return l.stopErr
	}
	l.stopped[handle] = true
	return nil
}
func TestTerminateReviewerAttemptsEveryPanelOwnerAfterFailure(t *testing.T) {
	eng, st, launcher, _ := panelFixture(t, 1)
	reviews, err := st.ListReviewsBySession(t.Context(), "mer-1")
	if err != nil || len(reviews) != 2 {
		t.Fatalf("panel: %d %v", len(reviews), err)
	}
	failure := errors.New("first reviewer still running")
	stops := &failingPanelStopLauncher{panelLauncher: launcher, failedHandle: reviews[0].ReviewerHandleID, stopErr: failure, stopped: map[string]bool{}}
	eng.launcher = stops
	for range 2 {
		if _, err = eng.TerminateReviewer(t.Context(), "mer-1", "cost limit reached"); !errors.Is(err, failure) {
			t.Fatalf("lost unconfirmed stop: %v", err)
		}
		if !stops.stopped[reviews[1].ReviewerHandleID] {
			t.Fatal("first stop failure prevented second reviewer shutdown")
		}
		saved, _, err := st.GetReviewByID(t.Context(), reviews[0].ID)
		if err != nil || saved.ReviewerHandleID == "" {
			t.Fatalf("failed owner was forgotten: %+v %v", saved, err)
		}
	}
	if len(stops.attempts) != 4 {
		t.Fatalf("not every owner attempted on each retry: %v", stops.attempts)
	}
	stops.stopErr = nil
	if _, err = eng.TerminateReviewer(t.Context(), "mer-1", "cost limit reached"); err != nil {
		t.Fatal(err)
	}
	for _, r := range reviews {
		saved, _, err := st.GetReviewByID(t.Context(), r.ID)
		if err != nil || saved.ReviewerHandleID != "" {
			t.Fatalf("confirmed stop not cleared: %+v %v", saved, err)
		}
	}
}

type blockedPanelStopLauncher struct {
	*panelLauncher
	blocked                   string
	entered, release, healthy chan struct{}
}

func (l *blockedPanelStopLauncher) Destroy(ctx context.Context, handle string) error {
	if handle == l.blocked {
		close(l.entered)
		<-l.release
		return ctx.Err()
	}
	close(l.healthy)
	return nil
}
func TestTerminateReviewerBlockedOwnerDoesNotDelayPanel(t *testing.T) {
	eng, st, launcher, _ := panelFixture(t, 1)
	reviews, err := st.ListReviewsBySession(t.Context(), "mer-1")
	if err != nil || len(reviews) != 2 {
		t.Fatalf("reviews: %v %v", reviews, err)
	}
	stops := &blockedPanelStopLauncher{panelLauncher: launcher, blocked: reviews[0].ReviewerHandleID, entered: make(chan struct{}), release: make(chan struct{}), healthy: make(chan struct{})}
	eng.launcher = stops
	done := make(chan struct{})
	go func() { defer close(done); _, _ = eng.TerminateReviewer(t.Context(), "mer-1", "cost limit reached") }()
	defer func() { close(stops.release); <-done }()
	select {
	case <-stops.entered:
	case <-time.After(time.Second):
		t.Fatal("first reviewer did not enter stop")
	}
	select {
	case <-stops.healthy:
	case <-time.After(time.Second):
		t.Fatal("blocked first reviewer prevented healthy panel shutdown")
	}
	saved, _, err := st.GetReviewByID(t.Context(), reviews[0].ID)
	if err != nil || saved.ReviewerHandleID == "" {
		t.Fatalf("unconfirmed reviewer lost ownership: %+v %v", saved, err)
	}
}

func TestFailedPanelRerunSuppliesFreshSynthesisQueue(t *testing.T) {
	e, st, launcher, first := panelFixture(t, 1)
	ctx := t.Context()
	runs, err := st.ListReviewRunsBySession(ctx, "mer-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if run.ParentRunID == "" {
			continue
		}
		status, verdict, body := domain.ReviewRunComplete, domain.VerdictApproved, "ready"
		if run.ReviewID != first.Run.ReviewID {
			status, verdict, body = domain.ReviewRunFailed, domain.VerdictNone, "report submission denied"
		}
		if _, err := st.UpdateReviewRunResult(ctx, run.ID, status, verdict, body, "", false); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.ReconcileReviewPanels(ctx); err != nil {
		t.Fatal(err)
	}
	failed, _, err := st.GetReviewRun(ctx, first.Run.ID)
	if err != nil || failed.Status != domain.ReviewRunFailed || failed.PanelDispatched {
		t.Fatalf("failed panel = %+v, %v", failed, err)
	}
	retry, err := e.TriggerWithOptions(ctx, "mer-1", TriggerOptions{Rerun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !retry.Created || retry.Run.ID == first.Run.ID {
		t.Fatalf("rerun reused failed panel: %+v", retry)
	}
	runs, err = st.ListReviewRunsBySession(ctx, "mer-1")
	if err != nil {
		t.Fatal(err)
	}
	var reports []domain.ReviewRun
	for _, run := range runs {
		if run.ParentRunID == retry.Run.ID {
			reports = append(reports, run)
		}
	}
	if len(reports) != 2 {
		t.Fatalf("reports = %+v", reports)
	}
	for index, run := range reports {
		if _, err := st.UpdateReviewRunResult(ctx, run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "checked", "", false); err != nil {
			t.Fatal(err)
		}
		if err := e.ReconcileReviewPanels(ctx); err != nil {
			t.Fatal(err)
		}
		panel, _, err := st.GetReviewRun(ctx, retry.Run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if panel.PanelDispatched != (index == len(reports)-1) {
			t.Fatalf("barrier opened at report %d: %+v", index, panel)
		}
	}
	final := launcher.specs[len(launcher.specs)-1]
	if final.ReportOnly || final.RunID != retry.Run.ID || len(final.SupportingReports) != 2 {
		t.Fatalf("wrong synthesis identity: %+v", final)
	}
	old, _, err := st.GetReviewRun(ctx, first.Run.ID)
	if err != nil || old.Status != domain.ReviewRunFailed {
		t.Fatalf("rerun reopened old panel: %+v, %v", old, err)
	}
}

func TestImplementationNativePanelWithoutNewTargets(t *testing.T) {
	e, st, launcher, root := panelFixture(t, 1)
	runs, err := st.ListReviewRunsBySession(t.Context(), "mer-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range runs {
		if run.ParentRunID != "" {
			if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "clean", "", false); err != nil {
				t.Fatal(err)
			}
		}
	}
	before := len(launcher.specs)
	for range 2 {
		out, err := e.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{Source: domain.ReviewTriggerAuto, Harness: root.Run.Harness, Expected: &AutoBatch{EffectKey: "reconcile", PanelBatchID: root.Run.BatchID, ReconcileOnly: true}})
		if err != nil || out.Created || out.SkipReason != "panel_reconciled" {
			t.Fatal(err, out.SkipReason)
		}
	}
	if len(launcher.specs) != before+1 || launcher.specs[before].RunID != root.Run.ID {
		t.Fatal("expected one primary synthesis")
	}
}

type interruptedPanelStore struct{ *sqlite.Store }

func (s interruptedPanelStore) CreateReviewPanel(ctx context.Context, ids []string, snapshot string, rows []domain.Review, runs []domain.ReviewRun) error {
	if err := s.Store.CreateReviewPanel(ctx, ids, snapshot, rows, runs); err != nil {
		return err
	}
	panic("stopped after panel commit")
}

func TestLegacyPanelInterruptedBeforeLaunch(t *testing.T) {
	ctx := t.Context()
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	launcher := &panelLauncher{}
	deps := Deps{Store: interruptedPanelStore{st}, Sessions: fakeSessions{rec: worker, ok: true}, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}}, Launcher: launcher}
	require.PanicsWithValue(t, "stopped after panel commit", func() {
		_, _ = New(deps).triggerBatch(ctx, worker.ID, TriggerOptions{Source: domain.ReviewTriggerAuto})
	})
	deps.Store = st
	for range 2 {
		require.NoError(t, New(deps).ReconcileReviewPanels(ctx))
	}
	runs, err := st.ListReviewRunsBySession(ctx, worker.ID)
	require.NoError(t, err)
	require.Len(t, runs, 3)
	for _, run := range runs {
		require.Equal(t, domain.ReviewRunFailed, run.Status, run.ID)
	}
	require.Empty(t, launcher.specs)
	require.NoError(t, st.WorkflowRead(ctx, func(q *gen.Queries) error {
		busy, err := q.TaskHasUnsettledWork(ctx, worker.ID)
		require.False(t, busy.Bool)
		return err
	}))
}

package review

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestDeepSeekSupportingSettingsPersistAndReconcileAfterRestart(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	config := domain.AgentConfig{Model: `["deepseek-official","deepseek-v4-flash"]`, Effort: "high", Permissions: domain.PermissionModeDefault}
	settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: "dsh-support", Harness: domain.ReviewerDeepSeek, AgentConfig: config})
	if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
		t.Fatal(err)
	}
	e = New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	saved, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil || saved.Reviewers[1].AgentConfig != config {
		t.Fatalf("saved=%+v err=%v", saved, err)
	}
	result, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var support domain.ReviewRun
	for _, run := range result.CreatedRuns {
		if run.ParentRunID == "" {
			continue
		}
		if run.Harness == domain.ReviewerDeepSeek {
			support = run
			continue
		}
		if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "primary draft", "", false); err != nil {
			t.Fatal(err)
		}
	}
	if support.ID == "" {
		t.Fatal("no independent DeepSeek run")
	}
	found := false
	for _, spec := range launcher.specs {
		if spec.Harness == domain.ReviewerDeepSeek {
			found = true
			if spec.AgentConfig != config || !spec.ReportOnly || spec.ReviewSessionID == result.Run.ReviewID {
				t.Fatalf("launch=%+v", spec)
			}
		}
	}
	if !found {
		t.Fatal("DeepSeek not launched")
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if launcher.notified {
		t.Fatal("primary passed missing-report barrier")
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), support.ID, domain.ReviewRunComplete, domain.VerdictChangesRequested, "DSH independent finding: bounds check at main.go:42", "", false); err != nil {
		t.Fatal(err)
	}
	e = New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	prompt, _ := reviewTexts(launcher.gotSpec)
	if !launcher.notified || !strings.Contains(prompt, "DSH independent finding") {
		t.Fatal("saved report not reconciled by primary")
	}
	main, _, err := st.GetReviewRun(t.Context(), result.Run.ID)
	if err != nil || main.Status != domain.ReviewRunRunning || main.Verdict != domain.VerdictNone {
		t.Fatalf("supporting report prematurely completed panel: %+v %v", main, err)
	}
}

func TestDeepSeekFailedAndCancelledReportsCannotApprovePanel(t *testing.T) {
	for _, status := range []domain.ReviewRunStatus{domain.ReviewRunFailed, domain.ReviewRunCancelled} {
		t.Run(string(status), func(t *testing.T) {
			e, st, launcher, result := panelHarnessFixture(t, 1, domain.ReviewerDeepSeek)
			for _, run := range result.CreatedRuns {
				if run.Harness == domain.ReviewerDeepSeek {
					if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, status, domain.VerdictNone, "native turn unavailable", "", false); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			main, _, err := st.GetReviewRun(t.Context(), result.Run.ID)
			if err != nil || main.Status != domain.ReviewRunFailed || launcher.notified {
				t.Fatalf("failed member released barrier: %+v %v", main, err)
			}
		})
	}
	e, st, _, _ := panelHarnessFixture(t, 1, domain.ReviewerDeepSeek)
	if _, err := e.Cancel(t.Context(), "mer-1"); err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListRunningReviewRunsBySession(t.Context(), "mer-1")
	if err != nil || len(runs) != 0 {
		t.Fatalf("running after cancel=%+v %v", runs, err)
	}
}

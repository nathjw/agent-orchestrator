package review

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestTaskReviewerSettingsBeforePRAndPersistedSelection(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: st, PRs: prAt(""), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}}, Launcher: launcher})
	settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil || len(settings.Reviewers) != 2 {
		t.Fatalf("settings=%+v error=%v", settings, err)
	}
	settings.Reviewers[0].Harness = domain.ReviewerClaudeCode
	settings.Reviewers[0].AgentConfig.Model = "new-primary"
	settings.Reviewers[1].Disabled = true
	if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 0 || len(launcher.destroyedHandles) != 0 {
		t.Fatal("settings started or stopped a runtime")
	}
	e = New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	saved, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil || saved.Reviewers[0] != settings.Reviewers[0] || !saved.Reviewers[1].Disabled {
		t.Fatalf("settings lost after restart: %+v %v", saved, err)
	}
	session, _, _ := st.GetSession(t.Context(), worker.ID)
	if session.ReviewerHarness != domain.ReviewerClaudeCode || session.ReviewerConfig.Model != "new-primary" {
		t.Fatal("auto-review scheduler preference not saved")
	}
	if _, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 1 || launcher.specs[0].AgentConfig.Model != "new-primary" {
		t.Fatalf("launches=%+v", launcher.specs)
	}
}

func TestTaskReviewerSettingsCannotSkipPrimaryOrChangeRoster(t *testing.T) {
	e, _, _, _ := panelFixture(t, 1)
	for _, change := range []func(*domain.TaskReviewerSettings){
		func(s *domain.TaskReviewerSettings) { s.Reviewers[0].Disabled = true },
		func(s *domain.TaskReviewerSettings) { s.Reviewers = s.Reviewers[1:] },
		func(s *domain.TaskReviewerSettings) { s.Reviewers[1].ID = "primary" },
		func(s *domain.TaskReviewerSettings) { s.Reviewers[0].Harness = "unknown" },
	} {
		settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
		change(&settings)
		if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); !errors.Is(err, ErrInvalid) {
			t.Fatalf("error=%v", err)
		}
	}
}

func TestTaskReviewerSettingsEditActivePanelAndSkipWait(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "new", true: "existing-panel"}[legacy], func(t *testing.T) {
			e, st, launcher, result := panelFixture(t, 2)
			if legacy {
				run, _, _ := st.GetReviewRun(t.Context(), result.Run.ID)
				var snapshot panelSnapshot
				if err := json.Unmarshal([]byte(run.PanelSnapshot), &snapshot); err != nil {
					t.Fatal(err)
				}
				snapshot.MemberSettings = nil
				encoded, _ := json.Marshal(snapshot)
				// Use the same atomic persistence path to emulate a panel created by an older daemon.
				settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
				if err := st.SaveTaskReviewerSettings(t.Context(), "mer-1", settings, map[string]string{run.ID: string(encoded)}, nil); err != nil {
					t.Fatal(err)
				}
			}
			settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
			settings.Reviewers[0].Harness = domain.ReviewerClaudeCode
			settings.Reviewers[0].AgentConfig.Model = "future-primary"
			settings.Reviewers[1].AgentConfig.Model = "future-supporter"
			if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 3 || len(launcher.destroyedHandles) != 0 {
				t.Fatal("edit replaced active reviewers")
			}
			listed, err := e.List(t.Context(), "mer-1")
			if err != nil || listed.ReviewerSurface.ReviewID != result.Run.ReviewID {
				t.Fatalf("editing future settings hid active primary: %+v %v", listed, err)
			}

			// A concurrent automatic retry cannot launch a competing primary.
			if _, err := e.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{}); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 3 {
				t.Fatal("settings caused competing launch")
			}
			runs, _ := st.ListReviewRunsBySession(t.Context(), "mer-1")
			var skippedID string
			for _, spec := range launcher.specs {
				if spec.AgentConfig.Model == "cheap-0" {
					skippedID = spec.RunID
				}
			}
			for _, run := range runs {
				if run.ParentRunID == "" || run.ID == skippedID {
					continue
				}
				if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "report", "", false); err != nil {
					t.Fatal(err)
				}
			}
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 3 {
				t.Fatal("did not wait for supporting reviewer")
			}
			settings.Reviewers[1].Disabled = true
			if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
				t.Fatal(err)
			}
			// Restart before reconciliation: the skip and its barrier identity must survive.
			e = New(Deps{Store: st, Sessions: e.sessions, PRs: e.prs, Launcher: launcher})
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 4 {
				t.Fatalf("waiting primary not released: launches=%d", len(launcher.specs))
			}
			final := launcher.specs[3]
			if final.Harness != result.Run.Harness || final.AgentConfig.Model == "future-primary" {
				t.Fatal("running primary settings changed")
			}
			skipped, _, _ := st.GetReviewRun(t.Context(), skippedID)
			if skipped.Status != domain.ReviewRunCancelled || skipped.Verdict != domain.VerdictNone {
				t.Fatalf("skip counted as approval: %+v", skipped)
			}
			prompt, _ := reviewTexts(final)
			if !strings.Contains(prompt, "Skipped by user") {
				t.Fatal("primary was not informed of skip")
			}
		})
	}
}

func TestTaskReviewerSettingsRetryUsesNewSupportingModel(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
	settings.Reviewers[1].Harness = domain.ReviewerCodex
	settings.Reviewers[1].AgentConfig.Model = "retry-model"
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
		t.Fatal(err)
	}
	for _, run := range result.CreatedRuns {
		if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunFailed, domain.VerdictNone, "usage limit", "", false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, spec := range launcher.specs[2:] {
		if spec.ReportOnly && !spec.PrimaryDraft && spec.Harness == domain.ReviewerCodex && spec.AgentConfig.Model == "retry-model" {
			found = true
		}
	}
	if !found {
		t.Fatalf("retry ignored new settings: %+v", launcher.specs)
	}
}

func TestTaskReviewerSettingsKeepsCompletedReportWhenSkipped(t *testing.T) {
	e, st, _, result := panelFixture(t, 1)
	var report domain.ReviewRun
	for _, run := range result.CreatedRuns {
		if run.ParentRunID != "" && run.ReviewID != result.Run.ReviewID {
			report = run
		}
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), report.ID, domain.ReviewRunComplete, domain.VerdictChangesRequested, "retained finding", "", false); err != nil {
		t.Fatal(err)
	}
	settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
	settings.Reviewers[1].Disabled = true
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
		t.Fatal(err)
	}
	saved, _, _ := st.GetReviewRun(t.Context(), report.ID)
	if saved.Status != domain.ReviewRunComplete || saved.Body != "retained finding" {
		t.Fatalf("completed report lost: %+v", saved)
	}
}

func TestTaskReviewerSettingsSingleReviewerRetryReplacesModel(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 0)
	settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
	settings.Reviewers[0].AgentConfig.Model = "replacement-model"
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), result.Run.ID, domain.ReviewRunFailed, domain.VerdictNone, "usage limit", "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.TriggerWithOptions(t.Context(), "mer-1", TriggerOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 2 || launcher.specs[1].AgentConfig.Model != "replacement-model" || launcher.notified {
		t.Fatalf("reused old model: %+v", launcher.specs)
	}
}

func TestTaskReviewerSettingsSkipsFailedSupportingLaunch(t *testing.T) {
	e, st, launcher, result := panelFixture(t, 1)
	for _, run := range result.CreatedRuns {
		if run.ParentRunID == "" {
			continue
		}
		status, verdict, body := domain.ReviewRunComplete, domain.VerdictApproved, "primary draft"
		if run.ReviewID != result.Run.ReviewID {
			status, verdict, body = domain.ReviewRunFailed, domain.VerdictNone, "usage limit"
		}
		if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, status, verdict, body, "", false); err != nil {
			t.Fatal(err)
		}
	}
	settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
	settings.Reviewers[1].Disabled = true
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
		t.Fatal(err)
	}
	if err := e.ReconcileReviewPanels(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 3 || !launcher.notified {
		t.Fatal("failed supporting report still blocks primary")
	}
}

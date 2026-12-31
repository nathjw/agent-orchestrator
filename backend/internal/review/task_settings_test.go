package review

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
			if mode, err := e.TaskReviewerMode(t.Context(), "mer-1"); err != nil || mode != "native" {
				t.Fatalf("active native reviewers should remain editable: mode=%q error=%v", mode, err)
			}
			if legacy {
				run, _, _ := st.GetReviewRun(t.Context(), result.Run.ID)
				var snapshot panelSnapshot
				if err := json.Unmarshal([]byte(run.PanelSnapshot), &snapshot); err != nil {
					t.Fatal(err)
				}
				snapshot.MemberSettings = nil
				encoded, _ := json.Marshal(snapshot)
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

func TestTaskReviewerSettingsAppendUsesPanelForEveryTrigger(t *testing.T) {
	for _, source := range []domain.ReviewTriggerSource{domain.ReviewTriggerManual, domain.ReviewTriggerAgent, domain.ReviewTriggerAuto} {
		t.Run(string(source), func(t *testing.T) {
			st := newSQLiteReviewStore(t)
			worker := liveWorker()
			seedReviewWorker(t, st, worker)
			launcher := &panelLauncher{}
			e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
			settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
			if err != nil {
				t.Fatal(err)
			}
			// Same-harness members must keep separate identities and reports.
			for _, id := range []string{"new-one", "new-two"} {
				settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: id, Harness: settings.Reviewers[0].Harness, AgentConfig: domain.AgentConfig{Model: id, Effort: "high", Permissions: domain.PermissionModeAuto}})
			}
			if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 0 {
				t.Fatal("saving settings launched reviewers")
			}
			// New task choices survive engine recreation and changing project defaults.
			e = New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}}, Launcher: launcher})
			opts := TriggerOptions{Source: source}
			if source == domain.ReviewTriggerAuto {
				opts.Harness = settings.Reviewers[0].Harness
				opts.Expected = &AutoBatch{EffectKey: "panel", Heads: map[string]string{"https://github.com/o/r/pull/1": "sha1"}}
			}
			result, err := e.TriggerWithOptions(t.Context(), worker.ID, opts)
			if err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 3 {
				t.Fatalf("launches=%+v", launcher.specs)
			}
			var pending string
			for _, spec := range launcher.specs {
				if !spec.ReportOnly {
					t.Fatal("reviewer allowed to publish before reports")
				}
				if spec.PrimaryDraft {
					prompt, _ := reviewTexts(spec)
					if !strings.Contains(prompt, "waiting for the additional reports") || !strings.Contains(prompt, "do not publish") {
						t.Fatal("primary missing waiting instructions")
					}
				} else {
					if spec.AgentConfig.Effort != "high" || spec.AgentConfig.Permissions != domain.PermissionModeAuto || spec.Harness != settings.Reviewers[0].Harness {
						t.Fatalf("config lost: %+v", spec)
					}
					if spec.AgentConfig.Model == "new-two" {
						pending = spec.RunID
						continue
					}
				}
				if _, err := st.UpdateReviewRunResult(t.Context(), spec.RunID, domain.ReviewRunComplete, domain.VerdictApproved, "report", "", false); err != nil {
					t.Fatal(err)
				}
			}
			if pending == "" {
				t.Fatal("missing second added reviewer")
			}
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 3 {
				t.Fatal("primary did not wait for every added reviewer")
			}
			if _, err := st.UpdateReviewRunResult(t.Context(), pending, domain.ReviewRunComplete, domain.VerdictChangesRequested, "added reviewer finding", "", false); err != nil {
				t.Fatal(err)
			}
			if err := e.ReconcileReviewPanels(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != 4 {
				t.Fatal("primary not resumed after all reports")
			}
			final := launcher.specs[3]
			if final.ReportOnly || len(final.SupportingReports) != 3 || final.RunID != result.Run.ID {
				t.Fatalf("invalid synthesis: %+v", final)
			}
			prompt, _ := reviewTexts(final)
			if !strings.Contains(prompt, "added reviewer finding") {
				t.Fatal("new report missing from synthesis")
			}
		})
	}
}

func TestTaskReviewerSettingsAppendDuringReviewOnlyAffectsNextAttempt(t *testing.T) {
	for _, count := range []int{0, 1} {
		t.Run(fmt.Sprintf("existing-supporters-%d", count), func(t *testing.T) {
			e, st, launcher, first := panelFixture(t, count)
			before, _, _ := st.GetReviewRun(t.Context(), first.Run.ID)
			settings, err := e.TaskReviewerSettings(t.Context(), "mer-1")
			if err != nil {
				t.Fatal(err)
			}
			settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: "added", Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "added", Effort: "high", Permissions: domain.PermissionModeAcceptEdits}})
			if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
				t.Fatal(err)
			}
			after, _, _ := st.GetReviewRun(t.Context(), first.Run.ID)
			var beforePanel, afterPanel panelSnapshot
			if before.PanelSnapshot != "" {
				if err := json.Unmarshal([]byte(before.PanelSnapshot), &beforePanel); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal([]byte(after.PanelSnapshot), &afterPanel); err != nil {
					t.Fatal(err)
				}
			}
			if beforePanel.ExpectedReports != afterPanel.ExpectedReports || !reflect.DeepEqual(beforePanel.MemberSettings, afterPanel.MemberSettings) || len(launcher.specs) != count+1 || len(launcher.destroyedHandles) != 0 {
				t.Fatal("addition changed active attempt")
			}
			if _, err := e.triggerBatch(t.Context(), "mer-1", TriggerOptions{Source: domain.ReviewTriggerAuto}); err != nil {
				t.Fatal(err)
			}
			if len(launcher.specs) != count+1 {
				t.Fatal("auto trigger replaced active attempt")
			}
			for _, run := range first.CreatedRuns {
				if _, err := st.UpdateReviewRunResult(t.Context(), run.ID, domain.ReviewRunFailed, domain.VerdictNone, "failed attempt", "", false); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.triggerBatch(t.Context(), "mer-1", TriggerOptions{Source: domain.ReviewTriggerAuto}); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, spec := range launcher.specs[count+1:] {
				if spec.AgentConfig.Model == "added" && spec.ReportOnly && !spec.PrimaryDraft && spec.AgentConfig.Permissions == domain.PermissionModeAcceptEdits {
					found = true
				}
			}
			if !found {
				t.Fatal("next attempt ignored addition")
			}
		})
	}
}

func TestTaskReviewerSettingsRejectsInvalidAppendAndStaleRoster(t *testing.T) {
	for name, change := range map[string]func(*domain.TaskReviewerSettings){
		"empty-id":            func(s *domain.TaskReviewerSettings) { s.Reviewers[2].ID = "" },
		"whitespace-id":       func(s *domain.TaskReviewerSettings) { s.Reviewers[2].ID = " new " },
		"duplicate-primary":   func(s *domain.TaskReviewerSettings) { s.Reviewers[2].ID = "primary" },
		"duplicate-supporter": func(s *domain.TaskReviewerSettings) { s.Reviewers[2].ID = s.Reviewers[1].ID },
		"harness":             func(s *domain.TaskReviewerSettings) { s.Reviewers[2].Harness = "unknown" },
		"approval":            func(s *domain.TaskReviewerSettings) { s.Reviewers[2].AgentConfig.Permissions = "unknown" },
		"reorder":             func(s *domain.TaskReviewerSettings) { s.Reviewers[1], s.Reviewers[2] = s.Reviewers[2], s.Reviewers[1] },
		"limit": func(s *domain.TaskReviewerSettings) {
			for i := 0; i < 7; i++ {
				s.Reviewers = append(s.Reviewers, domain.TaskReviewer{ID: fmt.Sprintf("extra-%d", i), Harness: domain.ReviewerCodex, Disabled: true})
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, launcher, _ := panelFixture(t, 1)
			settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
			settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: "new", Harness: domain.ReviewerCodex})
			change(&settings)
			if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); !errors.Is(err, ErrInvalid) {
				t.Fatalf("error=%v", err)
			}
			saved, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
			if len(saved.Reviewers) != 2 || len(launcher.specs) != 2 {
				t.Fatal("invalid append changed state")
			}
		})
	}
	e, _, _, _ := panelFixture(t, 0)
	stale, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
	next := domain.TaskReviewerSettings{Reviewers: append([]domain.TaskReviewer{}, stale.Reviewers...)}
	for i := 0; i < 8; i++ {
		next.Reviewers = append(next.Reviewers, domain.TaskReviewer{ID: fmt.Sprintf("new-%d", i), Harness: domain.ReviewerCodex})
	}
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", next); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", stale); !errors.Is(err, ErrInvalid) {
		t.Fatalf("stale roster accepted: %v", err)
	}
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", next); err != nil {
		t.Fatalf("identical retry rejected: %v", err)
	}
}

func TestTaskReviewerSettingsAppendAfterCompletedHeadAndSkip(t *testing.T) {
	e, st, launcher, first := panelFixture(t, 0)
	if _, err := st.UpdateReviewRunResult(t.Context(), first.Run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "approved", "", false); err != nil {
		t.Fatal(err)
	}
	settings, _ := e.TaskReviewerSettings(t.Context(), "mer-1")
	settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: "added", Harness: domain.ReviewerClaudeCode, Disabled: true})
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
		t.Fatal(err)
	}
	e.prs = prAt("sha2")
	second, err := e.triggerBatch(t.Context(), "mer-1", TriggerOptions{Source: domain.ReviewTriggerAuto})
	if err != nil {
		t.Fatal(err)
	}
	if len(launcher.specs) != 2 || launcher.specs[1].ReportOnly {
		t.Fatal("skipped addition launched")
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), second.Run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "approved", "", false); err != nil {
		t.Fatal(err)
	}
	settings.Reviewers[1].Disabled = false
	if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
		t.Fatal(err)
	}
	e.prs = prAt("sha3")
	third, err := e.triggerBatch(t.Context(), "mer-1", TriggerOptions{Source: domain.ReviewTriggerAuto})
	if err != nil {
		t.Fatal(err)
	}
	if !third.Created || len(launcher.specs) != 4 {
		t.Fatal("new head did not use required addition")
	}
	for _, spec := range launcher.specs[2:] {
		if !spec.ReportOnly || spec.TargetSHA != "sha3" {
			t.Fatalf("new head bypassed panel: %+v", spec)
		}
	}
}

func TestTaskReviewerSettingsAppendOverridesQueueSnapshot(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	worker.ClientRequestID = "work:queue-lead-item"
	seedReviewWorker(t, st, worker)
	if err := st.EnsureWorkQueue(t.Context(), worker.ProjectID, "lane", worker.CreatedAt); err != nil {
		t.Fatal(err)
	}
	item, err := st.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{
		ID: "item", ProjectID: worker.ProjectID, LaneID: "lane", Prompt: "Review", CreationHash: "item",
		Settings: domain.WorkQueueSettings{Lead: domain.RoleOverride{Harness: worker.Harness, AgentConfig: domain.AgentConfig{Model: "lead-model", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode, AgentConfig: domain.AgentConfig{Model: "queue-supporter"}}}}, CreatedAt: worker.CreatedAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	item.LeadSessionID = worker.ID
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(settings.Reviewers) != 2 || settings.Reviewers[1].AgentConfig.Model != "queue-supporter" {
		t.Fatalf("queue snapshot missing: %+v", settings)
	}
	settings.Reviewers = append(settings.Reviewers, domain.TaskReviewer{ID: "task-addition", Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "task-supporter"}})
	if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
		t.Fatal(err)
	}
	if _, err := e.triggerBatch(t.Context(), worker.ID, TriggerOptions{Source: domain.ReviewTriggerAuto}); err != nil {
		t.Fatal(err)
	}
	models := map[string]bool{}
	for _, spec := range launcher.specs {
		models[spec.AgentConfig.Model] = true
	}
	if len(launcher.specs) != 3 || !models["queue-supporter"] || !models["task-supporter"] {
		t.Fatalf("queue additions ignored: %+v", launcher.specs)
	}
	snapshot, found, err := st.ReviewQueueSettings(t.Context(), worker.ID)
	if err != nil || !found || len(snapshot.AdditionalReviewers) != 1 {
		t.Fatalf("task edit changed admission snapshot: %+v %v", snapshot, err)
	}
}

func TestWorkflowReservationRejectsChangedSupportingReviewer(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	engine := New(Deps{Store: st, Sessions: st, PRs: prAt("head"), Projects: fakeProjects{cfg: domain.ProjectConfig{AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}, {Harness: domain.ReviewerCodex}}}}})
	ctx := t.Context()
	approved, err := engine.TaskReviewerSettings(ctx, worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	changed := approved
	changed.Reviewers = append([]domain.TaskReviewer(nil), approved.Reviewers...)
	changed.Reviewers[2].Disabled = true
	if _, err = engine.SaveTaskReviewerSettings(ctx, worker.ID, changed); err != nil {
		t.Fatal(err)
	}
	result, err := engine.ReserveWorkflowPass(ctx, worker.ID, "pass", "batch", "https://github.com/o/r/pull/1", "head", "base", approved)
	if !errors.Is(err, ErrInvalid) || !result.NotAccepted {
		t.Fatalf("reserved with outdated roster: %+v %v", result, err)
	}
	if runs, err := st.ListReviewRunsBySession(ctx, worker.ID); err != nil || len(runs) != 0 {
		t.Fatal(runs, err)
	}
}

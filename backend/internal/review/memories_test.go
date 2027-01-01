package review

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestReviewerMemoryOptInLaunchRefreshRestore(t *testing.T) {
	for _, harness := range []domain.ReviewerHarness{domain.ReviewerCodex, domain.ReviewerClaudeCode} {
		for _, choice := range []string{"default", "on", "off"} {
			t.Run(string(harness)+choice, func(t *testing.T) {
				reads := 0
				current := "FIRST MEMORY"
				var failure error
				l := &agentLauncher{dataDir: t.TempDir(), memories: func(_ context.Context, id domain.ProjectID) (string, error) {
					reads++
					if id != "project" {
						t.Fatalf("wrong host/project scope: %s", id)
					}
					return current, failure
				}}
				spec := LaunchSpec{WorkerID: "worker", ProjectID: "project", BatchID: "batch", RunID: "run", Harness: harness}
				if choice != "default" {
					enabled := choice == "on"
					spec.AgentConfig.UseMemories = &enabled
				}
				want := choice == "on" && harness != domain.ReviewerClaudeCode
				for _, phase := range []LaunchSpec{{}, {ReportOnly: true}, {ReportOnly: true, PrimaryDraft: true}, {Independent: true}, {Independent: true, InternalOnly: true}, {SupportingReports: []domain.ReviewRun{{Body: "report"}}}} {
					spec.ReportOnly, spec.PrimaryDraft, spec.Independent, spec.InternalOnly, spec.SupportingReports = phase.ReportOnly, phase.PrimaryDraft, phase.Independent, phase.InternalOnly, phase.SupportingReports
					inv, err := l.prepareInvocation(t.Context(), spec)
					if err != nil {
						t.Fatal(err)
					}
					for _, file := range []string{inv.SystemPromptFile, inv.TaskPromptFile} {
						text, err := os.ReadFile(file)
						if err != nil || strings.Contains(string(text), current) != (want && file == inv.TaskPromptFile) {
							t.Fatalf("memory inclusion %s: %v", file, err)
						}
					}
				}
				current = "UPDATED MEMORY"
				resolved, err := l.withGuidance(t.Context(), spec)
				if err != nil {
					t.Fatal(err)
				}
				inv, err := l.prepareIdleInvocation(resolved)
				if err != nil {
					t.Fatal(err)
				}
				text, err := os.ReadFile(inv.SystemPromptFile)
				if err != nil || strings.Contains(string(text), "MEMORY") {
					t.Fatal("idle restore pinned the memory index")
				}
				spec.RunID = "next"
				next, err := l.prepareInvocation(t.Context(), spec)
				if err != nil {
					t.Fatal(err)
				}
				text, err = os.ReadFile(next.TaskPromptFile)
				if err != nil || strings.Contains(string(text), current) != want || strings.Contains(string(text), "FIRST MEMORY") {
					t.Fatal("next task did not refresh memories")
				}
				failure = errors.New("unreadable memory index")
				_, err = l.prepareInvocation(t.Context(), spec)
				if want && !errors.Is(err, failure) {
					t.Fatalf("lost error %v", err)
				}
				if !want && (err != nil || reads != 0) {
					t.Fatalf("opted-out reviewer read memory: %d %v", reads, err)
				}
			})
		}
	}
}

func TestReviewerMemoryConfigRoundTripAndOverride(t *testing.T) {
	enabled, disabled := true, false
	base := domain.AgentConfig{Model: "model", UseMemories: &enabled}
	merged := mergeReviewerAgentConfig(base, domain.AgentConfig{Effort: "high"})
	if merged.UseMemories == nil || !*merged.UseMemories {
		t.Fatal("partial tuning dropped memory choice")
	}
	merged = mergeReviewerAgentConfig(merged, domain.AgentConfig{UseMemories: &disabled})
	if merged.UseMemories == nil || *merged.UseMemories {
		t.Fatal("explicit opt-out ignored")
	}
	data, err := json.Marshal(merged)
	if err != nil {
		t.Fatal(err)
	}
	var restored domain.AgentConfig
	if err = json.Unmarshal(data, &restored); err != nil || !merged.Equal(restored) {
		t.Fatal("persisted memory choice changed config equality")
	}
	if restored.IsZero() {
		t.Fatal("explicit false is not empty")
	}
}

func TestReviewerMemoryRosterPersistenceAndFrozenPanel(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	enabled, disabled := true, false
	config := domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{UseMemories: &enabled}}}, AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{UseMemories: &disabled}}}}
	launcher := &panelLauncher{}
	e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Projects: fakeProjects{cfg: config}, Launcher: launcher})
	settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
		t.Fatal(err)
	}
	e = New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	saved, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, member := range saved.Reviewers {
		if !member.AgentConfig.Equal(settings.Reviewers[i].AgentConfig) {
			t.Fatal("memory choice lost after restart")
		}
	}
	result, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	run, _, err := st.GetReviewRun(t.Context(), result.Run.ID)
	if err != nil {
		t.Fatal(err)
	}
	var frozen panelSnapshot
	if err = json.Unmarshal([]byte(run.PanelSnapshot), &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.Main.AgentConfig.UseMemories == nil || !*frozen.Main.AgentConfig.UseMemories {
		t.Fatal("primary memory choice not frozen")
	}
	foundPrimary, foundSupporting := false, false
	for _, spec := range launcher.specs {
		if spec.PrimaryDraft {
			foundPrimary = true
			if spec.AgentConfig.UseMemories == nil || !*spec.AgentConfig.UseMemories {
				t.Fatal("primary opt-in lost")
			}
		} else if spec.ReportOnly {
			foundSupporting = true
			if spec.AgentConfig.UseMemories == nil || *spec.AgentConfig.UseMemories {
				t.Fatal("supporting opt-out lost")
			}
		}
	}
	if !foundPrimary || !foundSupporting {
		t.Fatal("panel did not launch both roles")
	}
}

func TestReviewerMemoryOptOutReplacesPreviousLaunchWithoutTaskSettings(t *testing.T) {
	ctx := t.Context()
	store := &fakeStore{}
	worker := liveWorker()
	enabled, disabled := true, false
	projects := fakeProjects{cfg: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{
		Harness:     domain.ReviewerCodex,
		AgentConfig: domain.AgentConfig{UseMemories: &disabled},
	}}}}
	launcher := &fakeLauncher{handle: "memory-on", agentSessionID: "memory-session"}
	eng := newEngineForTest(store, fakeSessions{rec: worker, ok: true}, prAt("sha1"), projects, launcher)
	if _, saved, err := eng.savedTaskReviewerSettings(ctx, worker.ID); err != nil || saved {
		t.Fatalf("expected no saved task settings: saved=%v err=%v", saved, err)
	}
	first, err := trigger(ctx, eng, worker.ID, "", domain.AgentConfig{UseMemories: &enabled})
	if err != nil || !first.Created {
		t.Fatalf("first trigger: %+v %v", first, err)
	}
	if launcher.spawnCount != 1 || launcher.gotSpec.AgentConfig.UseMemories == nil || !*launcher.gotSpec.AgentConfig.UseMemories {
		t.Fatal("first pass did not launch with memories")
	}
	if _, err := store.UpdateReviewRunResult(ctx, first.Run.ID, domain.ReviewRunComplete, domain.VerdictApproved, "approved", "", false); err != nil {
		t.Fatal(err)
	}
	eng.prs = prAt("sha2")
	launcher.handle, launcher.agentSessionID, launcher.launchID = "memory-off", "", ""
	second, err := trigger(ctx, eng, worker.ID, "", domain.AgentConfig{UseMemories: &disabled})
	if err != nil || !second.Created {
		t.Fatalf("second trigger: %+v %v", second, err)
	}
	if launcher.spawnCount != 2 || launcher.notified || launcher.restored {
		t.Fatalf("opt-out reused the opted-in runtime: spawns=%d notified=%v restored=%v", launcher.spawnCount, launcher.notified, launcher.restored)
	}
	if launcher.gotSpec.AgentConfig.UseMemories == nil || *launcher.gotSpec.AgentConfig.UseMemories || launcher.gotSpec.AgentSessionID != "" {
		t.Fatalf("opt-out resumed old memory context: %+v", launcher.gotSpec)
	}
	if !launcher.destroyed || launcher.destroyedHandle != "memory-on" {
		t.Fatal("old opted-in runtime was not destroyed")
	}
	row, found, err := store.GetReviewBySessionAndHarness(ctx, worker.ID, domain.ReviewerCodex)
	if err != nil || !found || row.AgentConfig.UseMemories == nil || *row.AgentConfig.UseMemories || row.ReviewerHandleID != "memory-off" || row.AgentSessionID != "" {
		t.Fatalf("saved launch retained opted-in runtime: %+v %v", row, err)
	}
}

package review

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestTaskReviewerSettingsTerminalLaunchConfig(t *testing.T) {
	for _, nextModel := range []string{"", "custom"} {
		t.Run("next="+nextModel, func(t *testing.T) {
			st := newSQLiteReviewStore(t)
			worker := liveWorker()
			seedReviewWorker(t, st, worker)
			launcher := &fakeLauncher{handle: "terminal", agentSessionID: "native", alive: true}
			e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
			settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
			if err != nil {
				t.Fatal(err)
			}
			settings.Reviewers[0].AgentConfig.Model = "custom"
			if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
				t.Fatal(err)
			}
			first, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{})
			if err != nil {
				t.Fatal(err)
			}
			row, _, err := st.GetReviewBySessionAndHarness(t.Context(), worker.ID, first.Run.Harness)
			if err != nil || row.AgentConfig.Model != "custom" {
				t.Errorf("successful launch config not persisted: %+v %v", row.AgentConfig, err)
			}
			if _, err := st.UpdateReviewRunResult(t.Context(), first.Run.ID, domain.ReviewRunFailed, domain.VerdictNone, "usage limit", "", false); err != nil {
				t.Fatal(err)
			}
			settings.Reviewers[0].AgentConfig.Model = nextModel
			if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
				t.Fatal(err)
			}
			if _, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{}); err != nil {
				t.Fatal(err)
			}
			if nextModel == "" {
				if launcher.spawnCount != 2 || launcher.notified || launcher.gotSpec.AgentSessionID != "" {
					t.Fatalf("custom-to-default reused old model: %+v", launcher)
				}
			} else if launcher.spawnCount != 1 || !launcher.notified {
				t.Fatalf("unchanged custom model replaced terminal: %+v", launcher)
			}
			row, _, err = st.GetReviewBySessionAndHarness(t.Context(), worker.ID, first.Run.Harness)
			if err != nil || row.AgentConfig.Model != nextModel {
				t.Fatalf("next launch config=%+v error=%v", row.AgentConfig, err)
			}
		})
	}
}

func TestTaskReviewerSettingsExistingPrimarySetters(t *testing.T) {
	for _, setter := range []string{"session-preference", "switch"} {
		for _, clear := range []bool{false, true} {
			t.Run(setter+map[bool]string{false: "/explicit", true: "/inherit"}[clear], func(t *testing.T) {
				st := newSQLiteReviewStore(t)
				worker := liveWorker()
				seedReviewWorker(t, st, worker)
				project := fakeProjects{cfg: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex, AgentConfig: domain.AgentConfig{Model: "project-model", Effort: "high"}}}, AdditionalReviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}}
				launcher := &fakeLauncher{handle: "terminal", agentSessionID: "native", alive: true}
				e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Projects: project, Launcher: launcher})
				settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
				if err != nil {
					t.Fatal(err)
				}
				settings.Reviewers[0].Harness = domain.ReviewerClaudeCode
				settings.Reviewers[0].AgentConfig = domain.AgentConfig{Model: "roster-model"}
				settings.Reviewers[1].Disabled = true
				if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
					t.Fatal(err)
				}
				harness, config := domain.ReviewerCodex, domain.AgentConfig{Model: "setter-model"}
				want := domain.AgentConfig{Model: "setter-model", Effort: "high"}
				if clear {
					harness, config, want = "", domain.AgentConfig{}, domain.AgentConfig{Model: "project-model", Effort: "high"}
				}
				if setter == "switch" {
					if _, err := e.SwitchReviewer(t.Context(), worker.ID, harness, config); err != nil {
						t.Fatal(err)
					}
				} else if _, err := st.SetSessionReviewerConfig(t.Context(), worker.ID, harness, config, time.Now()); err != nil {
					t.Fatal(err)
				}
				resolved, err := e.TaskReviewerSettings(t.Context(), worker.ID)
				if err != nil || resolved.Reviewers[0].Harness != domain.ReviewerCodex || resolved.Reviewers[0].AgentConfig != want || !resolved.Reviewers[1].Disabled {
					t.Fatalf("setter and roster disagree: %+v error=%v", resolved, err)
				}
				if _, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{}); err != nil {
					t.Fatal(err)
				}
				if launcher.gotSpec.Harness != domain.ReviewerCodex || launcher.gotSpec.AgentConfig != want {
					t.Fatalf("launch ignored setter: %+v", launcher.gotSpec)
				}
				// Saving the roster again selects an exact configuration, including
				// agent defaults, instead of inheriting the project's custom model.
				resolved.Reviewers[0].AgentConfig = domain.AgentConfig{}
				if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, resolved); err != nil {
					t.Fatal(err)
				}
				resolved, err = e.TaskReviewerSettings(t.Context(), worker.ID)
				if err != nil || resolved.PrimaryFromSession || resolved.Reviewers[0].AgentConfig != (domain.AgentConfig{}) || !resolved.Reviewers[1].Disabled {
					t.Fatalf("explicit roster did not replace inheritance: %+v error=%v", resolved, err)
				}
			})
		}
	}
}

func TestTaskReviewerSettingsTriggerPolicies(t *testing.T) {
	for _, tc := range []struct {
		name   string
		opts   TriggerOptions
		reject bool
	}{
		{"cli", TriggerOptions{Source: domain.ReviewTriggerAgent, RejectReviewedHead: true}, true},
		{"cli-rerun", TriggerOptions{Source: domain.ReviewTriggerAgent, Rerun: true}, true},
		{"ui", TriggerOptions{}, false},
		{"auto", TriggerOptions{Source: domain.ReviewTriggerAuto}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, launcher, first := panelFixture(t, 1)
			settings, err := e.TaskReviewerSettings(t.Context(), "mer-1")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.SaveTaskReviewerSettings(t.Context(), "mer-1", settings); err != nil {
				t.Fatal(err)
			}
			result, err := e.TriggerWithOptions(t.Context(), "mer-1", tc.opts)
			if tc.reject {
				if !errors.Is(err, ErrReviewAlreadyRunning) {
					t.Fatalf("error=%v; wanted running-review rejection", err)
				}
			} else if err != nil || result.Created || result.Run.ID != first.Run.ID {
				t.Fatalf("ordinary reuse=%+v error=%v", result, err)
			}
			if len(launcher.specs) != 2 {
				t.Fatal("trigger launched competing review")
			}
		})
	}
}

func TestTaskReviewerSettingsFailedTerminalReplacementKeepsLaunchConfig(t *testing.T) {
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	seedReviewWorker(t, st, worker)
	launcher := &fakeLauncher{handle: "terminal", agentSessionID: "native", alive: true}
	e := New(Deps{Store: st, Sessions: st, PRs: prAt("sha1"), Launcher: launcher})
	settings, err := e.TaskReviewerSettings(t.Context(), worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	settings.Reviewers[0].AgentConfig.Model = "custom"
	if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
		t.Fatal(err)
	}
	first, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateReviewRunResult(t.Context(), first.Run.ID, domain.ReviewRunFailed, domain.VerdictNone, "usage limit", "", false); err != nil {
		t.Fatal(err)
	}
	settings.Reviewers[0].AgentConfig.Model = ""
	if _, err := e.SaveTaskReviewerSettings(t.Context(), worker.ID, settings); err != nil {
		t.Fatal(err)
	}
	launcher.spawnErr = errors.New("launch failed")
	if _, err := e.TriggerWithOptions(t.Context(), worker.ID, TriggerOptions{}); !errors.Is(err, launcher.spawnErr) {
		t.Fatalf("error=%v; wanted launch failure", err)
	}
	row, _, err := st.GetReviewBySessionAndHarness(t.Context(), worker.ID, first.Run.Harness)
	if err != nil || row.AgentConfig.Model != "custom" || row.AgentSessionID != "native" {
		t.Fatalf("failed replacement overwrote previous launch: %+v error=%v", row, err)
	}
}

func queueReviewerFixture(t *testing.T) (*Engine, *fakeLauncher, domain.SessionRecord) {
	t.Helper()
	ctx := t.Context()
	st := newSQLiteReviewStore(t)
	worker := liveWorker()
	worker.ClientRequestID = "work:queue-lead-item"
	worker.ReviewerHarness = domain.ReviewerDeepSeek
	enabled := true
	worker.ReviewerConfig = domain.AgentConfig{Model: "queue-model", UseMemories: &enabled}
	seedReviewWorker(t, st, worker)
	now := time.Now()
	if err := st.EnsureWorkQueue(ctx, worker.ProjectID, "lane", now); err != nil {
		t.Fatal(err)
	}
	_, err := st.CreateWorkQueueItem(ctx, domain.WorkQueueItem{
		ID: "item", ProjectID: worker.ProjectID, LaneID: "lane", Prompt: "Implement", CreationHash: "item", CreatedAt: now,
		Settings: domain.WorkQueueSettings{
			Lead: domain.RoleOverride{Harness: worker.Harness, AgentConfig: domain.AgentConfig{Model: "lead-model", Permissions: domain.PermissionModeAuto}},
			Mode: domain.SessionModeChat, AutoReview: true, AutoMerge: true,
			Reviewer: domain.ReviewerConfig{Harness: worker.ReviewerHarness, AgentConfig: worker.ReviewerConfig},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	projects := fakeProjects{cfg: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}}
	launcher := &fakeLauncher{handle: "deepseek-pane", alive: true}
	e := New(Deps{Store: st, Sessions: st, Projects: projects, PRs: prAt("sha1"), Launcher: launcher})
	return e, launcher, worker
}

func TestSwitchReviewerClearKeepsLiveQueuePrimary(t *testing.T) {
	ctx := t.Context()
	e, launcher, worker := queueReviewerFixture(t)
	started, err := e.TriggerWithOptions(ctx, worker.ID, TriggerOptions{Source: domain.ReviewTriggerAuto})
	if err != nil || !started.Created || started.Run.Harness != domain.ReviewerDeepSeek {
		t.Fatal(started, err)
	}
	got, err := e.SwitchReviewer(ctx, worker.ID, "", domain.AgentConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if launcher.destroyed || got.ReviewerHandleID != launcher.handle || got.ReviewerHarness != domain.ReviewerDeepSeek {
		t.Fatalf("destroyed=%t handle=%s reviewer=%s", launcher.destroyed, got.ReviewerHandleID, got.ReviewerHarness)
	}
	if len(got.Runs) != 1 || got.Runs[0].Status != domain.ReviewRunRunning || got.Runs[0].ID != started.Run.ID {
		t.Fatalf("running review was replaced or cancelled: %+v", got.Runs)
	}
}

func TestQueueReviewerConfigOnlyOverrideAndClear(t *testing.T) {
	for _, setter := range []string{"session", "switch"} {
		t.Run(setter, func(t *testing.T) {
			ctx := t.Context()
			e, launcher, worker := queueReviewerFixture(t)
			save := func(config domain.AgentConfig) {
				t.Helper()
				if setter == "switch" {
					if _, err := e.SwitchReviewer(ctx, worker.ID, "", config); err != nil {
						t.Fatal(err)
					}
				} else if ok, err := e.store.SetSessionReviewerConfig(ctx, worker.ID, "", config, time.Now()); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			disabled := false
			save(domain.AgentConfig{UseMemories: &disabled})
			if _, err := e.TriggerWithOptions(ctx, worker.ID, TriggerOptions{Source: domain.ReviewTriggerAuto}); err != nil {
				t.Fatal(err)
			}
			want := worker.ReviewerConfig
			want.UseMemories = &disabled
			if launcher.gotSpec.Harness != worker.ReviewerHarness || !launcher.gotSpec.AgentConfig.Equal(want) {
				t.Fatalf("config-only launch ignored opt-out: %+v", launcher.gotSpec.AgentConfig)
			}
			save(domain.AgentConfig{})
			roster, err := e.TaskReviewerSettings(ctx, worker.ID)
			if err != nil || len(roster.Reviewers) == 0 || !roster.Reviewers[0].AgentConfig.Equal(worker.ReviewerConfig) {
				t.Fatalf("empty clear failed: %+v %v", roster, err)
			}
		})
	}
}

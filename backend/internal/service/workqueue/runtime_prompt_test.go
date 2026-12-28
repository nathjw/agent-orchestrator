package workqueue

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

func TestLaunchCarriesSavedWorkflowInTaskMessage(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	for _, tc := range []struct {
		name       string
		taskType   domain.TaskType
		autoMerge  bool
		autoReview bool
	}{
		{"default implementation", "", true, true},
		{"automatic merge", domain.TaskImplementation, true, true},
		{"manual merge", domain.TaskImplementation, false, true},
		{"automatic review disabled", domain.TaskImplementation, false, false},
		{"planning", domain.TaskPlanning, false, false},
		{"review", domain.TaskPRReview, false, false},
	} {
		for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
			t.Run(tc.name+"/"+string(mode), func(t *testing.T) {
				st := sqlitetest.MustOpen(t)
				caller, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat})
				if err != nil {
					t.Fatal(err)
				}
				coord := coordination.New(coordination.Deps{Store: st, HoldWork: func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }})
				rt := SessionRuntime{Store: st, Coordination: coord}
				item := domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: caller.ID, Prompt: "Implement the requested change. Preserve my explicit restrictions.", Settings: settingsFixture()}
				item.Settings.TaskType = tc.taskType
				item.Settings.Mode = mode
				item.Settings.AutoMerge = tc.autoMerge
				item.Settings.AutoReview = tc.autoReview
				if tc.taskType == domain.TaskPRReview {
					item.Settings.Reviewer = domain.ReviewerConfig{Harness: domain.ReviewerCodex}
					item.Settings.Review = &domain.ReviewLaunch{PR: "7"}
				}
				work, err := rt.submitLaunch(t.Context(), item, false)
				if err != nil {
					t.Fatal(err)
				}
				var input coordination.Input
				if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
					t.Fatal(err)
				}
				if input.Spawn == nil || input.Spawn.Mode != mode || !input.Spawn.DeferInitialPrompt {
					t.Fatalf("lost deferred launch settings: %+v", input.Spawn)
				}
				if override := input.Spawn.AutoReviewOverride; override == nil || *override != tc.autoReview {
					t.Fatalf("expected explicit automatic review override %v", tc.autoReview)
				}
				prompt := input.Spawn.Prompt
				if want := item.Prompt + "\n\n" + domain.WorkQueueWorkflowInstructions(item); prompt != want {
					t.Fatalf("initial task message lost its saved workflow: %q", prompt)
				}
				if tc.taskType.WithDefault() == domain.TaskImplementation {
					for _, want := range []string{
						"push it and open/update its PR", "ao session claim-pr PR --no-takeover",
						"follow the task's review policy, then end the turn",
						"automatic review can start when enabled", "Do not watch or poll",
						"Address CI failures and review comments", "The daemon delivers them when enabled",
						"Direct human read-only, local-only, review-only, do-not-publish or Stop restrictions still win",
					} {
						if !strings.Contains(prompt, want) {
							t.Errorf("missing workflow obligation %q", want)
						}
					}
					if tc.autoMerge {
						if !strings.Contains(prompt, "until the tracked PR is merged. Do not merge it yourself") {
							t.Fatal("lost daemon-owned merge completion")
						}
					} else if !strings.Contains(prompt, "leave merging to the user") || strings.Contains(prompt, "Auto merge is enabled") {
						t.Fatal("manual merge policy changed")
					}
				} else if strings.Contains(prompt, "push it and open/update its PR") {
					t.Fatal("specialized task gained implementation publishing authority")
				}

				// Retry retains the accepted message and hash even if supplied settings change.
				item.Prompt = "A different brief"
				item.Settings.AutoMerge = false
				again, err := rt.Launch(t.Context(), item)
				if err != nil || again.ID != work.ID || again.PayloadJSON != work.PayloadJSON || again.RequestHash != work.RequestHash {
					t.Fatalf("retry rewrote accepted workflow: %+v, %v", again, err)
				}
			})
		}
	}
}

func TestLaunchPreservesPreviouslyAcceptedBriefWithoutWorkflow(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	caller, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat})
	if err != nil {
		t.Fatal(err)
	}
	coord := coordination.New(coordination.Deps{Store: st, HoldWork: func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }})
	item := domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: caller.ID, Prompt: "Previously accepted brief", Settings: settingsFixture()}
	work, err := coord.Submit(t.Context(), coordination.Input{
		RequestID: domain.WorkQueueLeadRequestID(item.ID), CallerSessionID: caller.ID,
		Operation: "spawn", NotificationPolicy: "on-completion",
		Spawn: &coordination.SpawnSpec{ProjectID: item.ProjectID, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Prompt: item.Prompt},
	})
	if err != nil {
		t.Fatal(err)
	}
	rt := SessionRuntime{Store: st, Coordination: coord}
	again, err := rt.Launch(t.Context(), item)
	if err != nil || again.ID != work.ID || again.PayloadJSON != work.PayloadJSON || again.RequestHash != work.RequestHash {
		t.Fatalf("retry rewrote existing launch: %+v, %v", again, err)
	}
}

func TestLaunchKeepsMaximumBriefWithWorkflowAndAttachments(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	caller, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindOrchestrator, Mode: domain.SessionModeChat})
	if err != nil {
		t.Fatal(err)
	}
	coord := coordination.New(coordination.Deps{Store: st, HoldWork: func(context.Context, domain.CoordinationWork) (bool, error) { return true, nil }})
	rt := SessionRuntime{Store: st, Coordination: coord}
	item := domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: caller.ID, Prompt: strings.Repeat("界", 34133) + ".", Settings: settingsFixture()}
	item.Settings.AutoMerge = true
	for range 8 {
		item.Attachments = append(item.Attachments, domain.WorkQueueAttachment{Path: "attachment-saved.txt", Bytes: 4})
	}
	if err := domain.ValidateWorkQueuePrompt(item.Prompt); err != nil {
		t.Fatal(err)
	}
	work, err := rt.submitLaunch(t.Context(), item, false)
	if err != nil {
		t.Fatal("maximum valid brief cannot launch with saved workflow", err)
	}
	var input coordination.Input
	if err := json.Unmarshal([]byte(work.PayloadJSON), &input); err != nil {
		t.Fatal(err)
	}
	if input.Spawn == nil || !strings.HasPrefix(input.Spawn.Prompt, item.Prompt+"\n\n"+domain.WorkQueueWorkflowInstructions(item)+"\n\n") ||
		!strings.HasSuffix(input.Spawn.Prompt, ".ao/attachments/attachment-8.txt") || input.Message != input.Spawn.Prompt {
		t.Fatal("launch truncated its brief, saved workflow or attachments")
	}
}

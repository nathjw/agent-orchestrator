package sessionmanager

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestSpecializedWorkflowPromptsOnSpawnAndRestore(t *testing.T) {
	for _, tc := range []struct {
		typ     domain.TaskType
		heading string
		issue   string
		output  domain.RequestedOutput
	}{
		{domain.TaskPlanning, "## Task Workflow: Planning", "Plan work for issue 42.", "exploration"},
		{domain.TaskPlanning, "## Task Workflow: Planning", "Plan work for issue 42.", ""},
		{domain.TaskPRReview, "## Task Workflow: PR Review", "Review the PR referenced by issue 42.", "exploration"},
	} {
		for _, prepared := range []bool{false, true} {
			name := string(tc.typ) + "/" + string(tc.output) + "/direct"
			if prepared {
				name = string(tc.typ) + "/" + string(tc.output) + "/prepared"
			}
			t.Run(name, func(t *testing.T) {
				m, st, _, _ := newManager()
				m.dataDir = t.TempDir()
				m.runBackground = func(work func()) { work() }
				agent := &recordingAgent{}
				m.agents = singleAgent{agent: agent}
				project := st.projects["mer"]
				project.RepoOriginURL = "https://github.com/acme/mercury"
				project.Config.AutoReview = true
				project.Config.WorkersRequestReview = true
				st.projects["mer"] = project
				cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, TaskType: tc.typ, IssueID: "42", RequestedOutput: tc.output}
				if prepared {
					token, err := m.PrepareTaskWorkspace(t.Context(), project)
					if err != nil {
						t.Fatal(err)
					}
					cfg.TaskPreparation = token
					cfg.IssueContext = "Title: Plan the change\nBody: Current issue context."
				}
				rec, _, _, err := m.Spawn(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(agent.lastLaunch.Prompt, tc.issue) {
					t.Errorf("wrong issue instructions: %s", agent.lastLaunch.Prompt)
				}
				for _, unwanted := range []string{"start implementing", "Implement the smallest", "push the branch", "create or update a PR/MR"} {
					if strings.Contains(agent.lastLaunch.Prompt, unwanted) {
						t.Errorf("specialized issue prompt includes %q", unwanted)
					}
				}
				if prepared && !strings.Contains(agent.lastLaunch.Prompt, "## Issue Context") {
					t.Error("provided issue context lost")
				}
				assertSpecializedPrompt := func(stage, prompt string) {
					t.Helper()
					if tc.typ == domain.TaskPRReview && !strings.Contains(prompt, "ao review trigger") {
						t.Errorf("%s lost explicit review request instructions", stage)
					}
					if tc.typ == domain.TaskPlanning {
						if strings.Contains(prompt, "ao review trigger") {
							t.Errorf("%s includes review instructions for planning", stage)
						}
						for _, want := range []string{"workflow SESSION deliver", "Draft proposals remain subject to human approval", "No output preference means choose a suitable format; delivery is still required", "ao report --done do not deliver results", "outputReady: true"} {
							if !strings.Contains(prompt, want) {
								t.Errorf("%s lost %s", stage, want)
							}
						}
					}
					if tc.output != "" && !strings.Contains(prompt, "Requested output preference: "+string(tc.output)) {
						t.Errorf("%s lost output preference", stage)
					}
					if !strings.Contains(prompt, tc.heading) {
						t.Errorf("%s lost saved workflow instructions", stage)
					}
					for _, unwanted := range []string{"## Native Review", "This project asks workers to request it", "## Daemon Auto Merge"} {
						if strings.Contains(prompt, unwanted) {
							t.Errorf("%s includes ineligible instructions %q", stage, unwanted)
						}
					}
				}
				assertSpecializedPrompt("spawn", agent.lastLaunch.SystemPrompt)
				rec = st.sessions[rec.ID]
				rec.IsTerminated = true
				rec.Metadata.AgentSessionID = "native-specialized-task"
				st.sessions[rec.ID] = rec
				if _, err := m.RestoreWithMode(t.Context(), rec.ID); err != nil {
					t.Fatal(err)
				}
				assertSpecializedPrompt("restore", agent.lastRestore.SystemPrompt)
			})
		}
	}
}

func TestSpecializedWorkflowPreservesExplicitTaskText(t *testing.T) {
	for _, typ := range []domain.TaskType{domain.TaskPlanning, domain.TaskPRReview} {
		cfg := ports.SpawnConfig{Kind: domain.KindWorker, TaskType: typ, Prompt: "Inspect the retry design.", BaseBranch: "feature/parent"}
		if got := buildPrompt(cfg); got != cfg.Prompt {
			t.Fatalf("%s rewrote explicit task text or required a new PR: %q", typ, got)
		}
		cfg.Prompt = ""
		if got := buildPrompt(cfg); got != "" {
			t.Fatalf("%s invented a kickoff turn: %q", typ, got)
		}
	}
}

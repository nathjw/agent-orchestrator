package sessionmanager

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestWorkerReviewPromptUsesEffectiveSessionPolicy(t *testing.T) {
	for _, tc := range []struct {
		name           string
		projectAuto    bool
		override       *bool
		workersRequest bool
		wantAuto       bool
	}{
		{name: "manual approval"},
		{name: "manual worker request", workersRequest: true},
		{name: "project automatic", projectAuto: true, wantAuto: true},
		{name: "queue enables automatic review", override: new(true), wantAuto: true},
		{name: "automatic precedes worker requests", override: new(true), workersRequest: true, wantAuto: true},
		{name: "task disables automatic review", projectAuto: true, override: new(false)},
		{name: "disabled automation preserves worker requests", projectAuto: true, override: new(false), workersRequest: true},
	} {
		for _, prepared := range []bool{false, true} {
			name := tc.name + "/ordinary"
			if prepared {
				name = tc.name + "/prepared"
			}
			t.Run(name, func(t *testing.T) {
				m, st, _, _ := newManager()
				m.dataDir = t.TempDir()
				m.runBackground = func(work func()) { work() }
				agent := &recordingAgent{}
				m.agents = singleAgent{agent: agent}
				project := st.projects["mer"]
				project.RepoOriginURL = "https://github.com/acme/mercury"
				project.Config.AutoReview = tc.projectAuto
				project.Config.WorkersRequestReview = tc.workersRequest
				st.projects["mer"] = project
				cfg := ports.SpawnConfig{ProjectID: "mer", Kind: domain.KindWorker, AutoReviewOverride: tc.override}
				if prepared {
					token, err := m.PrepareTaskWorkspace(t.Context(), project)
					if err != nil {
						t.Fatal(err)
					}
					cfg.TaskPreparation = token
				}
				session, _, _, err := m.Spawn(t.Context(), cfg)
				if err != nil {
					t.Fatal(err)
				}
				if st.sessions[session.ID].AutoReviewEnabled != tc.wantAuto {
					t.Fatalf("saved automatic review = %v, want %v", st.sessions[session.ID].AutoReviewEnabled, tc.wantAuto)
				}
				assertWorkerPRHandoff(t, agent.lastLaunch.SystemPrompt)
				assertWorkerReviewPolicy(t, agent.lastLaunch.SystemPrompt, tc.wantAuto, tc.workersRequest)

				// Restoring must use the saved task choice even if the project
				// default changed after launch.
				project.Config.AutoReview = !tc.wantAuto
				st.projects["mer"] = project
				rec := st.sessions[session.ID]
				rec.IsTerminated = true
				rec.Metadata.AgentSessionID = "native-review-policy"
				st.sessions[session.ID] = rec
				if _, err := m.RestoreWithMode(t.Context(), session.ID); err != nil {
					t.Fatal(err)
				}
				assertWorkerPRHandoff(t, agent.lastRestore.SystemPrompt)
				assertWorkerReviewPolicy(t, agent.lastRestore.SystemPrompt, tc.wantAuto, tc.workersRequest)

				// A later context rebuild also observes a task-local toggle.
				rec = st.sessions[session.ID]
				rec.AutoReviewEnabled = !tc.wantAuto
				st.sessions[session.ID] = rec
				prompt, err := m.buildSystemPrompt(t.Context(), rec.Kind, rec.ProjectID, rec.ID, rec.RequestedOutput)
				if err != nil {
					t.Fatal(err)
				}
				assertWorkerReviewPolicy(t, prompt, !tc.wantAuto, tc.workersRequest)
			})
		}
	}
}

func TestWorkerPRHandoffWithoutRootRemote(t *testing.T) {
	prompt := buildSystemPromptText(systemPromptConfig{Role: sessionPromptRoleWorker, Project: promptProject{ID: "workspace"}})
	assertWorkerPRHandoff(t, prompt)
}

func assertWorkerPRHandoff(t *testing.T, prompt string) {
	t.Helper()
	for _, want := range []string{
		"claimed and ready", "end the turn", "after pushing fixes", "Automatic review needs an idle session",
		"Do not watch, poll or sleep", "Reuse the claim and guide", "already tracked here", "delivers CI failures and review comments when enabled",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("missing PR handoff guidance %q", want)
		}
	}
}

func assertWorkerReviewPolicy(t *testing.T, prompt string, automatic, workersRequest bool) {
	t.Helper()
	policies := []string{
		"Review policy: ask the user",
		"Review policy: request a native review",
		"Review policy: automatic.",
	}
	want := 0
	if workersRequest {
		want = 1
	}
	if automatic {
		want = 2
	}
	for i, policy := range policies {
		if strings.Contains(prompt, policy) != (i == want) {
			t.Errorf("policy %q present=%v, want %v", policy, strings.Contains(prompt, policy), i == want)
		}
	}
}

func TestWorkerUsesOnlyCheckedOutChildRemotes(t *testing.T) {
	m, st, _, _ := newManager()
	st.projects["mer"] = domain.ProjectRecord{ID: "mer", Kind: domain.ProjectKindWorkspace}
	st.workspaceRepo["mer"] = []domain.WorkspaceRepoRecord{
		{Name: "local", RelativePath: "local"},
		{Name: "remote", RelativePath: "remote", RepoOriginURL: "https://github.com/example/remote"},
	}
	st.worktrees["old"] = []domain.SessionWorktreeRecord{{RepoName: domain.RootWorkspaceRepoName}, {RepoName: "local"}}
	for _, id := range []domain.SessionID{"old", "new"} {
		st.sessions[id] = domain.SessionRecord{ID: id, ProjectID: "mer", Kind: domain.KindWorker, AutoReviewEnabled: true}
		system, err := m.buildSystemPrompt(t.Context(), domain.KindWorker, "mer", id, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(system, "Review policy: automatic.") != (id == "new") || strings.Contains(system, "No configured remote") != (id == "old") {
			t.Errorf("wrong remote guidance for %s", id)
		}
	}
}

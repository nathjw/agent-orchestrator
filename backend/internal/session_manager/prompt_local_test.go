package sessionmanager

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestLocalProfileSpawnContextOmitsUnsupportedDesktopSections(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    domain.SessionKind
		project domain.ProjectID
	}{
		{name: "task", kind: domain.KindWorker, project: "mer"},
		{name: "orchestrator", kind: domain.KindOrchestrator, project: "mer"},
		{name: "general", kind: domain.KindWorker},
		{name: "additional", kind: domain.KindTaskAgent, project: "mer"},
	} {
		for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
			name := tc.name + "/" + string(mode)
			t.Run(name, func(t *testing.T) {
				m, st, _, _ := newManager()
				m.dataDir = t.TempDir()
				config := testRoleAgents()
				config.AgentRules = "Keep the worker's project rules."
				config.OrchestratorRules = "Keep the coordinator's project rules."
				st.projects["mer"] = domain.ProjectRecord{ID: "mer", Path: t.TempDir(), Config: config}
				cfg := ports.SpawnConfig{Kind: tc.kind, ProjectID: tc.project, RequestedMode: mode, Prompt: "Keep the human's task."}
				prompt, systemPrompt, err := m.buildSpawnTexts(ctx, cfg, "mer-7")
				if err != nil {
					t.Fatal(err)
				}
				if prompt != cfg.Prompt {
					t.Fatalf("user prompt = %q, want %q", prompt, cfg.Prompt)
				}
				for _, unwanted := range []string{
					"Opening the page in the Browser panel",
					"Showing pages in chat", "Session Artifacts",
					"html_render",
					"Write deliverables that are not part of a pull request",
					"Only files you register appear as this session's artifacts",
					"Only the user publishes an artifact, with Share in the Orchestrator desktop",
				} {
					if strings.Contains(systemPrompt, unwanted) {
						t.Errorf("private spawn context still advertises %q", unwanted)
					}
				}
				for _, wanted := range []string{
					"## Using the ao CLI", "Standing-instruction confidentiality",
					"## Deliverables and reporting", "ao render /tmp/page.html", "at most 1000 characters", "ao artifact list --session", "ao report list",
					"--steer", "cannot correct that turn", "do not silently queue a time-sensitive correction", "--notify independently controls",
					filepath.ToSlash(m.artifactDir("mer-7")),
					filepath.ToSlash(filepath.Join(m.dataDir, "skills", "using-ao", "SKILL.md")),
				} {
					if !strings.Contains(systemPrompt, wanted) {
						t.Errorf("private spawn context lost %q", wanted)
					}
				}
				artifactProject := string(tc.project)
				if artifactProject == "" {
					artifactProject = "__standalone__"
				}
				wantLink := "[Report](ao://sessions/" + artifactProject + "/mer-7/artifacts/report.md)"
				if !strings.Contains(systemPrompt, wantLink) {
					t.Errorf("missing fully resolved, session-owned artifact link %q", wantLink)
				}
				if tc.project != "" {
					want := config.AgentRules
					if tc.kind == domain.KindOrchestrator {
						want = config.OrchestratorRules
					}
					if !strings.Contains(systemPrompt, want) {
						t.Errorf("private spawn context lost project rule %q", want)
					}
				}
			})
		}
	}
}

// Spawn and restore both assemble multiple guidance sections. An artifact or
// automatic-review section must not reintroduce mandatory reports, and explicit
// human reporting requests must survive prompt assembly unchanged.
func TestLocalWorkerReportsAreOptInOnSpawnAndRestore(t *testing.T) {
	for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
		for _, taskType := range []domain.TaskType{domain.TaskImplementation, domain.TaskPlanning, domain.TaskPRReview} {
			t.Run(string(mode)+"/"+string(taskType), func(t *testing.T) {
				m, st, _, _ := newManager()
				m.dataDir = t.TempDir()
				st.projects["mer"] = domain.ProjectRecord{ID: "mer", Path: t.TempDir(), Config: testRoleAgents()}
				request := "Send an ao report --done when this assignment is finished."
				cfg := ports.SpawnConfig{Kind: domain.KindWorker, ProjectID: "mer", RequestedMode: mode, TaskType: taskType, Prompt: request}
				prompt, spawned, err := m.buildSpawnTexts(t.Context(), cfg, "mer-7")
				if err != nil {
					t.Fatal(err)
				}
				if prompt != request {
					t.Fatalf("explicit report request changed: %q", prompt)
				}
				st.sessions["mer-7"] = domain.SessionRecord{ID: "mer-7", ProjectID: "mer", Kind: domain.KindWorker, TaskType: taskType, Mode: mode}
				restored, err := m.buildSystemPrompt(t.Context(), domain.KindWorker, "mer", "mer-7", "")
				if err != nil {
					t.Fatal(err)
				}
				for _, text := range []string{spawned, restored} {
					for _, want := range []string{"Session-to-orchestrator reports are opt-in", "only when the user or an explicitly delegated task requests it", "--notify on-completion", "ao report list"} {
						if !strings.Contains(text, want) {
							t.Errorf("missing reporting contract %q", want)
						}
					}
					for _, unwanted := range []string{"after a meaningful milestone, run", "workers report completed assignments with", "when the whole assignment is finished, submit ao report", "other workers may use `ao report --checkpoint`"} {
						if strings.Contains(text, unwanted) {
							t.Errorf("assembled prompt requires unsolicited reports: %q", unwanted)
						}
					}
				}
			})
		}
	}
}

func TestLocalTaskAgentLeadIsExplicitOnSpawnAndRestore(t *testing.T) {
	m, st, _, _ := newManager()
	m.dataDir = t.TempDir()
	st.projects["mer"] = domain.ProjectRecord{ID: "mer", Path: t.TempDir(), Config: testRoleAgents()}
	cfg := ports.SpawnConfig{Kind: domain.KindTaskAgent, ProjectID: "mer", TaskParentID: "mer-lead", RequestedMode: domain.SessionModeChat}
	_, spawned, err := m.buildSpawnTexts(t.Context(), cfg, "mer-extra")
	if err != nil {
		t.Fatal(err)
	}
	st.sessions["mer-extra"] = domain.SessionRecord{ID: "mer-extra", ProjectID: "mer", Kind: domain.KindTaskAgent, TaskParentID: "mer-lead"}
	restored, err := m.buildSystemPrompt(t.Context(), domain.KindTaskAgent, "mer", "mer-extra", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, prompt := range []string{spawned, restored} {
		if !strings.Contains(prompt, "ao send --session mer-lead") || !strings.Contains(prompt, "Do not use ao report") {
			t.Fatalf("missing explicit lead/report guidance: %s", prompt)
		}
		sections := strings.SplitN(prompt, "## Deliverables and reporting", 2)
		if len(sections) != 2 || !strings.Contains(sections[1], filepath.ToSlash(m.artifactDir("mer-extra"))) ||
			!strings.Contains(sections[1], "[Report](ao://sessions/mer/mer-extra/artifacts/report.md)") ||
			strings.Contains(sections[1], filepath.ToSlash(m.artifactDir("mer-lead"))) {
			t.Fatalf("task agent artifact instructions must use its own root and link: %s", prompt)
		}
	}
}

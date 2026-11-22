//go:build ao_local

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
	} {
		for _, mode := range []domain.SessionMode{domain.SessionModeChat, domain.SessionModeTUI} {
			for _, browser := range []string{"", "http://127.0.0.1:8080"} {
				name := tc.name + "/" + string(mode)
				if browser != "" {
					name += "/legacy-browser-config"
				}
				t.Run(name, func(t *testing.T) {
					m, st, _, _ := newManager()
					m.dataDir = t.TempDir()
					m.agentBrowserURL = browser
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
						"Orchestrator desktop Browser panel", "Remote Browser panel",
						"Showing pages in chat", "Session Artifacts",
						"ao browser", "ao preview", "html_preview", "html_render", "ao render",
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
						filepath.ToSlash(filepath.Join(m.dataDir, "skills", "using-ao", "SKILL.md")),
					} {
						if !strings.Contains(systemPrompt, wanted) {
							t.Errorf("private spawn context lost %q", wanted)
						}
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
}

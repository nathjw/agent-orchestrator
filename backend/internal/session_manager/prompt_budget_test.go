package sessionmanager

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Bound Orchestrator-owned text; user/project rules and task context remain intact.
// Byte/4 is a comparison heuristic, not a model-specific tokenizer measurement.
func TestAssembledPromptBudgets(t *testing.T) {
	for _, tc := range []struct {
		name              string
		kind              domain.SessionKind
		typ               domain.TaskType
		standalone, queue bool
		limit             int
	}{
		{"implementation", domain.KindWorker, domain.TaskImplementation, false, false, 10000},
		{"planning", domain.KindWorker, domain.TaskPlanning, false, false, 8000},
		{"pr-review", domain.KindWorker, domain.TaskPRReview, false, false, 8000},
		{"orchestrator", domain.KindOrchestrator, domain.TaskImplementation, false, false, 10000},
		{"task-agent", domain.KindTaskAgent, domain.TaskImplementation, false, false, 6500},
		{"standalone", domain.KindWorker, domain.TaskImplementation, true, false, 6500},
		{"queue-implementation", domain.KindWorker, domain.TaskImplementation, false, true, 12000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, st, _, _ := newManager()
			m.dataDir = "/scratch/ao"
			cfg := testRoleAgents()
			cfg.AgentRules = "PROJECT_RULE_SENTINEL"
			cfg.OrchestratorRules = "PROJECT_RULE_SENTINEL"
			cfg.AutoReview = true
			st.projects["mer"] = domain.ProjectRecord{ID: "mer", Path: "/scratch/project", RepoOriginURL: "https://github.com/acme/project", Config: cfg}
			project := domain.ProjectID("mer")
			if tc.standalone {
				project = ""
			}
			if tc.queue {
				m.store = queuePromptStore{fakeStore: st, found: true, item: domain.WorkQueueItem{ID: "wq-owned", ProjectID: project, State: "in_progress", Settings: domain.WorkQueueSettings{AutoMerge: true}}}
			}
			spawn := ports.SpawnConfig{Kind: tc.kind, ProjectID: project, TaskType: tc.typ, RequestedMode: domain.SessionModeChat, Prompt: "USER_TASK_SENTINEL"}
			if tc.kind == domain.KindTaskAgent {
				spawn.TaskParentID = "mer-lead"
			}
			user, system, err := m.buildSpawnTexts(t.Context(), spawn, "mer-7")
			if err != nil {
				t.Fatal(err)
			}
			if user != spawn.Prompt || strings.Contains(system, user) {
				t.Fatal("task leaked into standing prompt")
			}
			if !tc.standalone && !strings.Contains(system, "PROJECT_RULE_SENTINEL") {
				t.Fatal("project rules lost")
			}
			if !strings.Contains(system, "ao guide TOPIC") || !strings.Contains(system, "/scratch/ao/skills/using-ao/guides/TOPIC.md") {
				t.Fatal("missing guide entry or absolute fallback")
			}
			if tc.queue && strings.Count(system, "Auto merge is enabled") != 1 {
				t.Fatal("queue authority must appear exactly once")
			}
			t.Logf("%s: %d bytes (~%d tokens)", tc.name, len(system), (len(system)+3)/4)
			if len(system) > tc.limit {
				t.Errorf("prompt has %d bytes, budget %d; move procedural detail to guides", len(system), tc.limit)
			}
		})
	}
}

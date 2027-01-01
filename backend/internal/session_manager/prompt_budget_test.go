package sessionmanager

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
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
		{"implementation", domain.KindWorker, domain.TaskImplementation, false, false, 6000},
		{"planning", domain.KindWorker, domain.TaskPlanning, false, false, 5000},
		{"pr-review", domain.KindWorker, domain.TaskPRReview, false, false, 5000},
		{"orchestrator", domain.KindOrchestrator, domain.TaskImplementation, false, false, 6000},
		{"task-agent", domain.KindTaskAgent, domain.TaskImplementation, false, false, 4500},
		{"standalone", domain.KindWorker, domain.TaskImplementation, true, false, 4000},
		{"queue-implementation", domain.KindWorker, domain.TaskImplementation, false, true, 6500},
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

// Exercise the two delivery channels together. Exclude the human brief and
// the index contents from the limit, but count any duplicated copy.
func TestQueueOpeningBudget(t *testing.T) {
	t.Setenv("TZ", "Australia/Brisbane")
	m, st, _, _ := newManager()
	m.dataDir = "/scratch/ao"
	m.agentCLI = &agentcli.Broker{}
	cfg := testRoleAgents()
	cfg.MemoryDirectory = t.TempDir()
	index := strings.Repeat("i", 1872)
	if err := os.WriteFile(filepath.Join(cfg.MemoryDirectory, "MEMORY.md"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	st.projects["demo"] = domain.ProjectRecord{ID: "demo", Kind: domain.ProjectKindWorkspace, Path: "/scratch/project", Config: cfg}
	st.sessions["demo-1"] = domain.SessionRecord{ID: "demo-1", Kind: domain.KindOrchestrator, ProjectID: "demo"}
	for _, name := range []string{"api", "web", "mobile", "common"} {
		st.workspaceRepo["demo"] = append(st.workspaceRepo["demo"], domain.WorkspaceRepoRecord{Name: name, RelativePath: name})
	}
	st.workspaceRepo["demo"][0].RepoOriginURL = "https://github.com/example/api"
	item := domain.WorkQueueItem{ID: "wq-1", ProjectID: "demo", State: "in_progress", Settings: domain.WorkQueueSettings{AutoMerge: true, AutoReview: true}}
	m.store = queuePromptStore{fakeStore: st, found: true, item: item}
	const brief = "USER_TASK_SENTINEL"
	message := brief + "\n\n" + domain.WorkQueueWorkflowInstructions(item)
	task, system, err := m.buildSpawnTexts(t.Context(), ports.SpawnConfig{Kind: domain.KindWorker, ProjectID: "demo", Harness: domain.HarnessCodex, UseMemories: true, AutoReviewOverride: &item.Settings.AutoReview, RequestedMode: domain.SessionModeChat, Prompt: message}, "demo-123")
	if err != nil {
		t.Fatal(err)
	}
	if task != message || strings.Count(system, index) != 1 || strings.Contains(system, brief) {
		t.Fatal("lost or duplicated task data")
	}
	if strings.Contains(system, domain.WorkQueueWorkflowInstructions(item)) || !strings.Contains(system, "Review policy: automatic.") {
		t.Fatal("duplicated queue task or missing review policy")
	}
	for _, want := range []string{"No routine pings", "Only use ao report when explicitly requested", "Return requested deliverables and links", "bounded retries", "Never retrigger failed reviews", "AO_CLI_*", "end the turn", "Do not watch, poll or sleep"} {
		if !strings.Contains(system, want) {
			t.Errorf("standing policy lost %q", want)
		}
	}
	total := len(system) + len(task) - len(brief)
	t.Logf("system %d + message %d = %d bytes with %d-byte index", len(system), len(task)-len(brief), total, len(index))
	if total-len(index) > 8000 {
		t.Errorf("queue overhead %d bytes", total-len(index))
	}
}

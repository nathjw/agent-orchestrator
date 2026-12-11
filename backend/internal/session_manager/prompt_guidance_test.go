package sessionmanager

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type guidanceDefaults struct {
	guidance domain.PromptGuidance
	err      error
}

func (d *guidanceDefaults) DefaultSessionMode(context.Context) domain.SessionMode {
	return domain.SessionModeTUI
}
func (d *guidanceDefaults) PromptGuidance(context.Context) (domain.PromptGuidance, error) {
	return d.guidance, d.err
}

func TestPromptGuidanceSpawnRestoreAndTaskIsolation(t *testing.T) {
	m, st, _, _ := newManager()
	m.dataDir = t.TempDir()
	defaults := &guidanceDefaults{guidance: domain.PromptGuidance{Implementation: "HOST IMPLEMENTATION", Planning: "HOST PLAN", Review: "REVIEW ONLY"}}
	m.defaults = defaults
	project := st.projects["mer"]
	project.Config.PromptGuidance = domain.PromptGuidance{Implementation: "PROJECT IMPLEMENTATION"}
	st.projects["mer"] = project
	for _, tc := range []struct {
		typ  domain.TaskType
		kind domain.SessionKind
		want string
	}{
		{domain.TaskImplementation, domain.KindWorker, "PROJECT IMPLEMENTATION"},
		{domain.TaskPlanning, domain.KindWorker, "HOST PLAN"},
		{domain.TaskImplementation, domain.KindTaskAgent, "PROJECT IMPLEMENTATION"},
	} {
		task, system, err := m.buildSpawnTexts(t.Context(), ports.SpawnConfig{ProjectID: "mer", Kind: tc.kind, TaskType: tc.typ, Prompt: "TASK ADDITION"}, "mer-7")
		if err != nil || !strings.Contains(system, tc.want) || task != "TASK ADDITION" || strings.Contains(system, "TASK ADDITION") || strings.Contains(system, "REVIEW ONLY") {
			t.Fatalf("spawn %s: %v %s", tc.typ, err, system)
		}
	}
	project.Config.PromptGuidance = domain.PromptGuidance{}
	st.projects["mer"] = project
	defaults.guidance.Implementation = "UPDATED HOST"
	restored, err := m.buildSystemPrompt(t.Context(), domain.KindWorker, "mer", "mer-7", "")
	if err != nil || !strings.Contains(restored, "UPDATED HOST") || strings.Contains(restored, "PROJECT IMPLEMENTATION") {
		t.Fatalf("restore: %v %s", err, restored)
	}
	standalone, err := m.buildSystemPrompt(t.Context(), domain.KindWorker, "", "solo", "")
	if err != nil || !strings.Contains(standalone, "UPDATED HOST") {
		t.Fatalf("standalone: %v %s", err, standalone)
	}
	defaults.err = errors.New("settings unavailable")
	if _, err := m.buildSystemPrompt(t.Context(), domain.KindWorker, "mer", "mer-7", ""); !errors.Is(err, defaults.err) {
		t.Fatalf("settings failure swallowed: %v", err)
	}
}

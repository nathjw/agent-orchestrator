package review

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
)

// Include file handoff text and measure what a reused conversation receives.
func TestReviewerPromptBudget(t *testing.T) {
	dir := t.TempDir()
	index := strings.Repeat("i", 1872)
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	l := &agentLauncher{dataDir: dir, memories: func(ctx context.Context, _ domain.ProjectID) (string, error) { return memory.ReviewPrompt(ctx, dir) }}
	spec := launchSpec()
	spec.Harness = domain.ReviewerCodex
	spec.WorkerID = "demo-123"
	spec.BatchID = "native-" + strings.Repeat("b", 64)
	spec.RunID = strings.Repeat("r", 36)
	spec.TargetSHA = strings.Repeat("a", 40)
	spec.PRURL = "https://github.com/example/project/pull/123"
	enabled := true
	spec.AgentConfig.UseMemories = &enabled
	inv, err := l.prepareInvocation(t.Context(), spec)
	if err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	system, task := read(inv.SystemPromptFile), read(inv.TaskPromptFile)
	pass := len(inv.Prompt) + len(task)
	t.Logf("system %d + pass %d (file %d) = %d bytes with %d-byte index", len(system), pass, len(task), len(system)+pass, len(index))
	if strings.Count(system+task, index) != 1 || !strings.Contains(task, index) {
		t.Error("only the fresh task should contain memories")
	}
	if pass-len(index) > 3300 || len(system)+pass-len(index) > 5400 {
		t.Errorf("review overhead %d + %d bytes", len(system), pass-len(index))
	}
}

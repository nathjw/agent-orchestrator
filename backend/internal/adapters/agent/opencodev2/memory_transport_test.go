package opencodev2

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestMemoryIndexThroughTerminalConfiguration(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	for _, index := range []string{strings.Repeat("x", 200*1024), strings.Repeat("<", 24*1024)} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(index), 0600); err != nil {
			t.Fatal(err)
		}
		prompt, err := memory.Prompt(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "system.md")
		if err := os.WriteFile(file, []byte(prompt), 0600); err != nil {
			t.Fatal(err)
		}
		for _, nativeID := range []string{"", "native-resume"} {
			for _, fileBacked := range []bool{false, true} {
				cfg := ports.LaunchConfig{SessionID: "memory", SystemPrompt: prompt}
				if fileBacked {
					cfg.SystemPrompt = ""
					cfg.SystemPromptFile = file
				}
				argv, err := command(t.Context(), "opencode", cfg, nativeID)
				if err == nil || !strings.Contains(err.Error(), "launch transport limit") {
					t.Fatalf("oversized config accepted: %v", err)
				}
				if argv != nil {
					t.Fatal("returned launch command after rejection")
				}
			}
		}
	}
}

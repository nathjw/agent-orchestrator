package opencodev2acp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
)

func TestMemoryIndexThroughACPConfiguration(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	for _, tc := range []struct {
		name, index string
		reject      bool
	}{
		{"ordinary", "- [Preferences](preferences.md)", false},
		{"200 KiB", strings.Repeat("x", 200*1024), true},
		{"JSON expansion", strings.Repeat("<", 24*1024), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(tc.index), 0600); err != nil {
				t.Fatal(err)
			}
			prompt, err := memory.Prompt(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			// Both cold starts and resumes use this configuration path.
			for _, nativeID := range []string{"", "native-resume"} {
				_, env, err := configure(t.Context(), acpdriver.LaunchConfig{SessionID: "memory", SystemPrompt: "Standing rules\n" + prompt, ProviderConversationID: nativeID})
				if tc.reject {
					if err == nil || !strings.Contains(err.Error(), "launch transport limit") {
						t.Fatalf("oversized encoded config accepted: %v", err)
					}
					if env != nil {
						t.Fatal("returned launch environment after rejection")
					}
				} else if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

package opencodeacp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func TestLargeMemoryIndexUsesPrivatePromptFile(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	dir, dataDir := t.TempDir(), t.TempDir()
	var previousPath, previousPrompt string
	for _, nativeID := range []string{"", "native-resume"} {
		index := nativeID + strings.Repeat("<", 200*1024)
		if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(index), 0600); err != nil {
			t.Fatal(err)
		}
		prompt, err := memory.Prompt(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		_, env, err := configure(t.Context(), acpdriver.LaunchConfig{DataDir: dataDir, SessionID: "memory", SystemPrompt: prompt, ProviderConversationID: nativeID, Env: map[string]string{"OPENCODE_CONFIG_CONTENT": `{"provider":{"local":{"name":"preserved"}}}`}})
		if err != nil {
			t.Fatal(err)
		}
		if len(env["OPENCODE_CONFIG_CONTENT"]) >= 128*1024 {
			t.Fatal("prompt remained in environment")
		}
		var config struct {
			Agent    map[string]struct{ Prompt string }
			Provider map[string]any
		}
		if err := json.Unmarshal([]byte(env["OPENCODE_CONFIG_CONTENT"]), &config); err != nil {
			t.Fatal(err)
		}
		if config.Provider["local"] == nil {
			t.Fatal("lost existing provider configuration")
		}
		if len(config.Agent) != 4 {
			t.Fatal("lost permission modes")
		}
		path := ""
		for _, agent := range config.Agent {
			if !strings.HasPrefix(agent.Prompt, "{file:") || !strings.HasSuffix(agent.Prompt, "}") {
				t.Fatal("missing native file reference")
			}
			file := strings.TrimSuffix(strings.TrimPrefix(agent.Prompt, "{file:"), "}")
			if path != "" && path != file {
				t.Fatal("permission modes do not share the same snapshot")
			}
			path = file
			content, err := os.ReadFile(file)
			if err != nil || string(content) != prompt {
				t.Fatalf("prompt file lost memory content: %v", err)
			}
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatal("prompt is not private")
		}
		if previousPath != "" {
			if path == previousPath {
				t.Fatal("restore reused stale prompt snapshot")
			}
			old, err := os.ReadFile(previousPath)
			if err != nil || string(old) != previousPrompt {
				t.Fatal("restore overwrote original process snapshot")
			}
		}
		previousPath, previousPrompt = path, prompt
		binary, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), binary, "-test.run=^$")
		cmd.Env = append(os.Environ(), "OPENCODE_CONFIG_CONTENT="+env["OPENCODE_CONFIG_CONTENT"])
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("launch environment rejected: %v %s", err, output)
		}
	}
}

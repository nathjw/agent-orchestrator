package deepseekharness

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestHeadlessLaunchAndRestoreCarrySelectedModelAndEffort(t *testing.T) {
	for _, restore := range []bool{false, true} {
		t.Run(map[bool]string{false: "launch", true: "restore"}[restore], func(t *testing.T) {
			dataDir := t.TempDir()
			config := ports.AgentConfig{Model: `["litellm","deepseek-v4.1-flash"]`, Effort: "xhigh"}
			plugin := &Plugin{resolvedBinary: "dsh"}
			var cmd []string
			var err error
			if restore {
				cfg := ports.RestoreConfig{DataDir: dataDir, Config: config, Prompt: "continue"}
				cfg.Session.ID = "ao-session"
				cfg.Session.Metadata = map[string]string{ports.MetadataKeyAgentSessionID: "native-session"}
				var ok bool
				cmd, ok, err = plugin.headlessRestoreCommand(context.Background(), cfg)
				if !ok && err == nil {
					t.Fatal("restore unsupported")
				}
			} else {
				cmd, err = plugin.headlessLaunchCommand(context.Background(), ports.LaunchConfig{DataDir: dataDir, SessionID: "ao-session", Config: config, Prompt: "task"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(cmd) < 6 || !reflect.DeepEqual(cmd[:4], []string{"dsh", "--profile", "headless", "--patch"}) {
				t.Fatalf("command = %#v", cmd)
			}
			path := cmd[4]
			if !strings.HasPrefix(path, dataDir+string(filepath.Separator)) {
				t.Fatalf("patch outside AO data: %q", path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var patch []struct {
				ID     string            `json:"id"`
				Config map[string]string `json:"config"`
			}
			if err := json.Unmarshal(data, &patch); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{"provider": "litellm", "model": "deepseek-v4.1-flash", "reasoningEffort": "xhigh"}
			if len(patch) != 1 || patch[0].ID != "agent-default-model" || !reflect.DeepEqual(patch[0].Config, want) {
				t.Fatalf("patch = %s", data)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(path)
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("patch permissions: %v, %v", info, err)
				}
			}
			if len(cmd) < 8 || cmd[5] != "--patch" || !strings.HasPrefix(cmd[6], dataDir+string(filepath.Separator)) {
				t.Fatalf("missing AO artifact scope patch: %#v", cmd)
			}
			if _, err := os.Stat(cmd[6]); err != nil {
				t.Fatalf("artifact scope patch: %v", err)
			}
			if restore && !reflect.DeepEqual(cmd[7:], []string{"--session-id", "native-session", "continue"}) {
				t.Fatalf("restore arguments = %#v", cmd)
			}
		})
	}
}

func TestLaunchSettingsDoNotMutateOtherLaunches(t *testing.T) {
	dataDir := t.TempDir()
	config := ports.AgentConfig{Model: `["litellm","deepseek-v4.1-flash"]`, Effort: "medium"}
	first, err := headlessSettingsArgs(context.Background(), dataDir, "../ao-session", config)
	if err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(first[1])
	if err != nil {
		t.Fatal(err)
	}
	config.Effort = "xhigh"
	second, err := headlessSettingsArgs(context.Background(), dataDir, "../ao-session", config)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(first[1])
	if err != nil {
		t.Fatal(err)
	}
	if first[1] == second[1] || string(before) != string(after) {
		t.Fatal("new choice mutated an existing launch")
	}
}

func TestLaunchSettingsRejectChoicesTheyCannotApply(t *testing.T) {
	for _, model := range []string{"", "litellm/deepseek", `[]`, `["litellm"]`, `["litellm",""]`, `["a","b","c"]`} {
		_, err := headlessSettingsArgs(context.Background(), t.TempDir(), "session", ports.AgentConfig{Model: model, Effort: "low"})
		if err == nil {
			t.Fatalf("accepted model %q without a valid route", model)
		}
	}
	if _, err := headlessSettingsArgs(context.Background(), "", "session", ports.AgentConfig{Model: `["a","b"]`}); err == nil {
		t.Fatal("accepted missing data directory")
	}
}

func TestModelOnlyLaunchLeavesEffortWithDSH(t *testing.T) {
	args, err := headlessSettingsArgs(context.Background(), t.TempDir(), "session", ports.AgentConfig{Model: `["litellm","deepseek-v4.1-flash"]`})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(args[1])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "reasoningEffort") {
		t.Fatal("model-only launch invented an effort")
	}
}

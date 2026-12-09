package deepseekharness

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestInstalledWorkerPolicy(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux bash/cc confinement fixture; native platform coverage required separately")
	}
	if os.Getenv("AO_TEST_DSH_POLICY") != "1" {
		t.Skip("set AO_TEST_DSH_POLICY=1 for installed native DSH policy/tool checks")
	}
	binary, err := exec.LookPath("dsh")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := filepath.Abs("worker_policy_native_test.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for _, selection := range []ports.PermissionMode{ports.PermissionModeDefault, ports.PermissionModeAuto, ports.PermissionModeAcceptEdits, ports.PermissionModeBypassPermissions} {
		t.Run(string(selection), func(t *testing.T) {
			root := t.TempDir()
			workspace := filepath.Join(root, "checkout")
			mailbox := filepath.Join(root, "mailbox")
			// /tmp is intentionally writable in workspace-write. Use a separate
			// disposable location under the checkout of the test runner instead.
			outside, err := os.MkdirTemp(".", ".dsh-outside-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(outside) })
			outside, err = filepath.Abs(outside)
			if err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{workspace, mailbox} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			mode := WorkerSandboxMode(selection)
			args, err := PolicySettingsArgs(t.Context(), root, "task-agent", "chat", mode, true, mailbox)
			if err != nil {
				t.Fatal(err)
			}
			patches := []map[string]any{
				{"id": "sandbox-policy", "config": map[string]any{"mode": "read-only"}},
				{"id": "acp", "disabled": true}, {"id": "acp-app-startup", "disabled": true},
				{"insert": []map[string]any{{"id": "ao-policy-test", "name": fixture, "config": map[string]any{"root": workspace, "mode": mode, "overlay": args[1], "outside": outside, "artifact": filepath.Join(root, "artifacts", "task-agent"), "mailbox": mailbox}}}},
			}
			raw, _ := json.Marshal(patches)
			patch := filepath.Join(root, "fixture.json")
			if err := os.WriteFile(patch, raw, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, append(append([]string{"--profile", "acp"}, args...), "--patch", patch)...)
			cmd.Dir = workspace
			for _, value := range os.Environ() {
				if !strings.HasPrefix(value, "AO_") && !strings.HasPrefix(value, "DSH_") {
					cmd.Env = append(cmd.Env, value)
				}
			}
			cmd.Env = append(cmd.Env, "DSH_HOME="+filepath.Join(root, "dsh"), "DSH_TELEMETRY_DISABLED=1")
			output, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(output), "AO_POLICY_OK") {
				t.Fatalf("native policy: %v\n%s", err, output)
			}
		})
	}
}

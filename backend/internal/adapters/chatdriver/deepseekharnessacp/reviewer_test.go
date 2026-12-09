package deepseekharnessacp

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestReviewerLaunchPolicy(t *testing.T) {
	for _, readOnly := range []bool{true, false} {
		cfg := acpdriver.LaunchConfig{SessionID: "review", DataDir: t.TempDir(), ReadOnly: readOnly, Env: map[string]string{"AO_REVIEW_SESSION_ID": "review", "AO_REVIEW_WORKER_SESSION_ID": "worker-1"}}
		args, _, err := configure(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(args) < 4 || args[len(args)-2] != "--patch" {
			t.Fatalf("args=%v", args)
		}
		raw, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			t.Fatal(err)
		}
		var patches []struct {
			Insert []struct {
				Name   string         `json:"name"`
				Config map[string]any `json:"config"`
			} `json:"insert"`
			Inject   []string       `json:"inject"`
			ID       string         `json:"id"`
			Config   map[string]any `json:"config"`
			Disabled bool           `json:"disabled"`
		}
		if err := json.Unmarshal(raw, &patches); err != nil {
			t.Fatal(err)
		}
		want := "workspace-write"
		if readOnly {
			want = "read-only"
		}
		if patches[0].Config["mode"] != want || patches[1].Config["policy"] != "ask" {
			t.Fatalf("policy=%s", raw)
		}
		for _, patch := range patches[2:8] {
			if !patch.Disabled {
				t.Fatalf("delegation/plugin tool enabled: %s", patch.ID)
			}
		}
		if readOnly {
			if len(patches) != 10 || len(patches[8].Insert) != 1 || strings.Join(patches[9].Inject, ",") != "acpAppStartup,aoWorkerPolicy,aoReviewerPolicy" {
				t.Fatalf("missing pre-execution guard or startup barrier: %s", raw)
			}
			guard := patches[8].Insert[0]
			script, err := os.ReadFile(guard.Name)
			if err != nil || string(script) != string(reviewerPolicyScript) || guard.Config["workerID"] != "worker-1" || guard.Config["submitPattern"] != claudecode.ReviewerSubmitCommandPattern() {
				t.Fatalf("guard=%+v err=%v", guard, err)
			}
		} else if len(patches) != 8 {
			t.Fatalf("explicit approval policy unexpectedly restricted: %s", raw)
		}
	}
}

func TestReviewerNativeGuard(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required for native guard tests")
	}
	cmd := exec.CommandContext(t.Context(), node, "--test", "reviewer_policy_test.mjs")
	cmd.Env = append(os.Environ(), "AO_TEST_SUBMIT_PATTERN="+claudecode.ReviewerSubmitCommandPattern())
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("native guard: %v\n%s", err, output)
	}
}

func TestReviewerPermissionPolicyPinsSubmissionAndFailsClosed(t *testing.T) {
	policy := reviewerReadOnly(acpdriver.LaunchConfig{Env: map[string]string{"AO_REVIEW_WORKER_SESSION_ID": "worker-1"}}).PermissionPolicy
	for _, tc := range []struct {
		name, tool, command string
		allow               bool
	}{
		{"submit", "bash", `printf '%s' '[]' | ao review submit --session worker-1 --reviews -`, true},
		{"status", "bash", `ao review ls worker-1 --json`, true},
		{"wrong worker", "bash", `printf '%s' '[]' | ao review submit --session worker-2 --reviews -`, false},
		{"extra command", "bash", `ao review ls worker-1 --json; touch changed`, false},
		{"write", "bash", `printf changed > file`, false},
		{"other tool", "write_file", `ao review ls worker-1 --json`, false},
		{"missing context", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := acpsdk.RequestPermissionRequest{ToolCall: acpsdk.ToolCallUpdate{Title: acpsdk.Ptr(tc.tool), RawInput: map[string]any{"command": tc.command}}, Options: []acpsdk.PermissionOption{{OptionId: "yes", Kind: acpsdk.PermissionOptionKindAllowOnce}, {OptionId: "no", Kind: acpsdk.PermissionOptionKindRejectOnce}}}
			// Even a later Auto setting cannot widen a read-only reviewer.
			got, handled := policy(ports.PermissionModeAuto, req)
			want := acpsdk.PermissionOptionId("no")
			if tc.allow {
				want = "yes"
			}
			if !handled || got != want {
				t.Fatalf("decision=%s/%v want %s", got, handled, want)
			}
			req.Options = nil
			if got, handled := policy(ports.PermissionModeAuto, req); got != "" || !handled {
				t.Fatal("unoffered decision did not cancel")
			}
		})
	}
}

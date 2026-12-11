package deepseekharnessacp

import (
	"context"
	"reflect"
	"strings"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"

	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestConfigureBootsTheACPProfile(t *testing.T) {
	args, env, err := configure(context.Background(), acpdriver.LaunchConfig{DataDir: t.TempDir(), SessionID: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 8 || !reflect.DeepEqual(args[:3], []string{"--profile", "acp", "--patch"}) {
		t.Fatalf("args = %#v", args)
	}
	// The profile owns the model route and credentials, so AO adds no overlay.
	if len(env) != 0 {
		t.Fatalf("env = %#v, want none", env)
	}
}

func TestPromptFailureCodeOnlyRecognizesDeepSeekMissingRouteKey(t *testing.T) {
	const detail = `turn failed: llm-deepseek: no API key for provider route "deepseek-official"; store DEEPSEEK_API_KEY through the credentials service`
	for _, tc := range []struct {
		name string
		err  error
		want domain.ConversationFailureCode
	}{
		{"observed missing key", &acpsdk.RequestError{Code: -32603, Message: "Internal error", Data: detail}, domain.ConversationFailureProviderKeyMissing},
		{"message-only diagnostic", &acpsdk.RequestError{Code: -32603, Message: "Internal error: " + detail}, domain.ConversationFailureProviderKeyMissing},
		{"other route", &acpsdk.RequestError{Code: -32603, Message: "Internal error", Data: `turn failed: llm-deepseek: no API key for provider route "other";`}, ""},
		{"unrelated internal error", &acpsdk.RequestError{Code: -32603, Message: "Internal error", Data: "model service unavailable"}, ""},
		{"auth code", &acpsdk.RequestError{Code: -32000, Message: "Authentication required", Data: detail}, ""},
		{"unstructured error", &acpsdk.RequestError{Code: -32603, Message: detail}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := promptFailureCode(tc.err); got != tc.want {
				t.Fatalf("promptFailureCode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSessionOptionsCarryModelAndLiteralEffort(t *testing.T) {
	got := sessionOptions(ports.ChatTurnSettings{
		Model:  `["deepseek-official","deepseek-v4-flash"]`,
		Effort: "xhigh",
	})
	want := []acpdriver.SessionOption{
		{ID: "model", Value: `["deepseek-official","deepseek-v4-flash"]`},
		{ID: "reasoning_effort", Value: "xhigh"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("options\nwant: %#v\n got: %#v", want, got)
	}
}

func TestSessionOptionsOmitUnsetSettings(t *testing.T) {
	if got := sessionOptions(ports.ChatTurnSettings{}); got != nil {
		t.Fatalf("options = %#v, want nil", got)
	}
}

// Model-specific levels belong to DSH's live catalog, not a fixed AO vocabulary.
func TestSessionOptionsPreservePublishedEfforts(t *testing.T) {
	cases := map[string]string{
		"none":    "none",
		"minimal": "minimal",
		"off":     "off",
		"low":     "low",
		"medium":  "medium",
		"high":    "high",
		"xhigh":   "xhigh",
		"max":     "max",
		"80":      "80",
		"HIGH":    "HIGH",
		" low ":   "low",
	}
	for input, want := range cases {
		options := sessionOptions(ports.ChatTurnSettings{Effort: input})
		if len(options) != 1 || options[0].ID != "reasoning_effort" {
			t.Fatalf("effort %q produced %#v", input, options)
		}
		if options[0].Value != want {
			t.Fatalf("effort %q mapped to %q, want %q", input, options[0].Value, want)
		}
	}
}

func TestSessionOptionsPassThroughUnknownEffort(t *testing.T) {
	options := sessionOptions(ports.ChatTurnSettings{Effort: "turbo"})
	if len(options) != 1 || options[0].Value != "turbo" {
		t.Fatalf("options = %#v, want the value passed through", options)
	}
}

func TestPermissionPolicyAnswersOnceForAutoAndEdits(t *testing.T) {
	allow := acpsdk.PermissionOptionKindAllowOnce
	edit := acpsdk.ToolKindEdit
	params := func(kind *acpsdk.ToolKind) acpsdk.RequestPermissionRequest {
		return acpsdk.RequestPermissionRequest{
			ToolCall: acpsdk.ToolCallUpdate{Kind: kind},
			Options: []acpsdk.PermissionOption{
				{OptionId: "reject", Kind: acpsdk.PermissionOptionKindRejectOnce},
				{OptionId: "allow", Kind: allow},
			},
		}
	}

	// auto answers any request, once.
	if id, ok := permissionPolicy(ports.PermissionModeAuto, params(nil)); !ok || id != "allow" {
		t.Fatalf("auto = (%q, %v), want (allow, true)", id, ok)
	}
	// Bypass must match Terminal: accept native one-shot requests automatically.
	if id, ok := permissionPolicy(ports.PermissionModeBypassPermissions, params(nil)); !ok || id != "allow" {
		t.Fatalf("bypass=(%q,%v), want (allow,true)", id, ok)
	}
	// accept-edits answers edit-like tools only.
	if id, ok := permissionPolicy(ports.PermissionModeAcceptEdits, params(&edit)); !ok || id != "allow" {
		t.Fatalf("accept-edits on edit = (%q, %v), want (allow, true)", id, ok)
	}
	if _, ok := permissionPolicy(ports.PermissionModeAcceptEdits, params(nil)); ok {
		t.Fatal("accept-edits answered a non-edit tool")
	}
	// default stays out of the way entirely.
	if _, ok := permissionPolicy(ports.PermissionModeDefault, params(&edit)); ok {
		t.Fatal("default mode answered a permission request")
	}
}

func TestStandingInstructionsPreserveReviewerGuidance(t *testing.T) {
	if got := standingInstructions(acpdriver.LaunchConfig{SystemPrompt: "  follow AO rules  "}); got != "follow AO rules" {
		t.Fatal(got)
	}
	got := standingInstructions(acpdriver.LaunchConfig{SystemPrompt: "review this", ReadOnly: true})
	if !strings.HasPrefix(got, "review this\nRead-only reviewer tools:") {
		t.Fatal("missing reviewer guidance")
	}
}

func TestHarnessConstantMatchesTheRegistryKey(t *testing.T) {
	if domain.HarnessDeepSeek != "deepseek-harness" {
		t.Fatalf("harness = %q", domain.HarnessDeepSeek)
	}
}

func TestNativePolicyKeepsReviewerAuthoritySeparate(t *testing.T) {
	for _, mode := range []ports.PermissionMode{ports.PermissionModeDefault, ports.PermissionModeAuto, ports.PermissionModeAcceptEdits, ports.PermissionModeBypassPermissions} {
		for _, readOnly := range []bool{false, true} {
			got, artifacts := nativePolicy(acpdriver.LaunchConfig{Permissions: mode, ReadOnly: readOnly, Env: map[string]string{"AO_REVIEW_SESSION_ID": "review"}})
			want := "workspace-write"
			if readOnly {
				want = "read-only"
			}
			if got != want || artifacts {
				t.Fatalf("reviewer mode=%s readonly=%v: %s artifacts=%v", mode, readOnly, got, artifacts)
			}
		}
	}
}

func TestPrepareTurnPolicyRefusesPreIntegrationProvider(t *testing.T) {
	cfg := acpdriver.LaunchConfig{DataDir: t.TempDir(), SessionID: "worker"}
	if err := prepareTurnPolicy(t.Context(), cfg, ports.ChatTurnSettings{Approval: ports.PermissionModeBypassPermissions}); err == nil {
		t.Fatal("old provider silently accepted full access")
	}
	if _, _, err := configure(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := prepareTurnPolicy(t.Context(), cfg, ports.ChatTurnSettings{Approval: ports.PermissionModeBypassPermissions}); err != nil {
		t.Fatal(err)
	}
}

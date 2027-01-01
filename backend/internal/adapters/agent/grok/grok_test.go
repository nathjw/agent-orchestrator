package grok

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hooksjson"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentlaunch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestManifest(t *testing.T) {
	m := (&Plugin{}).Manifest()
	if m.ID != "grok" {
		t.Fatalf("ID = %q, want grok", m.ID)
	}
	if m.Name != "Grok Build" {
		t.Fatalf("Name = %q", m.Name)
	}
	hasAgent := false
	for _, c := range m.Capabilities {
		if c == adapters.CapabilityAgent {
			hasAgent = true
		}
	}
	if !hasAgent {
		t.Fatal("missing CapabilityAgent")
	}
}

func TestGetConfigSpecReportsModelAndEffort(t *testing.T) {
	spec, err := (&Plugin{}).GetConfigSpec(context.Background())
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if len(spec.Fields) != 2 || spec.Fields[0].Key != "model" || spec.Fields[1].Key != "effort" {
		t.Fatalf("unexpected fields: %#v", spec.Fields)
	}
}

func TestGetPromptDeliveryStrategy(t *testing.T) {
	s, err := (&Plugin{}).GetPromptDeliveryStrategy(context.Background(), ports.LaunchConfig{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if s != ports.PromptDeliveryAfterStart {
		t.Fatalf("strategy = %q, want after_start", s)
	}
}

func TestPromptReadinessHints(t *testing.T) {
	hints, err := (&Plugin{}).PromptReadinessHints(context.Background(), ports.LaunchConfig{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if hints.InitialDelay != 750*time.Millisecond || hints.PollInterval != 200*time.Millisecond || hints.Timeout != 8*time.Second || hints.Lines != 80 {
		t.Fatalf("hints = %#v", hints)
	}
	if !reflect.DeepEqual(hints.Patterns, []string{"Ctrl+x:shortcuts"}) {
		t.Fatalf("patterns = %#v, want the composer footer", hints.Patterns)
	}
	if !hints.RenderedScreen {
		t.Fatal("RenderedScreen = false; Grok's footer is only visible on the rendered alternate screen")
	}
	if !reflect.DeepEqual(hints.BlockingPatterns, []string{"Do you trust the contents of this directory?"}) {
		t.Fatalf("blocking patterns = %#v, want Grok's trust dialog heading", hints.BlockingPatterns)
	}
}

func TestGetLaunchCommand(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{
		Prompt:       "do the thing",
		SystemPrompt: "ao standing instructions",
		Permissions:  ports.PermissionModeBypassPermissions,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	wantPrefix := []string{"grok", "--no-auto-update", "--permission-mode", "bypassPermissions", "--rules", "ao standing instructions"}
	if !reflect.DeepEqual(cmd, wantPrefix) {
		t.Fatalf("cmd = %#v, want prefix %#v", cmd, wantPrefix)
	}
	if strings.Contains(strings.Join(cmd, " "), "system-prompt-override") {
		t.Fatalf("cmd = %#v must append rules, not override Grok's system prompt", cmd)
	}
	assertNoPromptFlag(t, cmd)
}

func TestGetLaunchCommandForwardsModelAndEffort(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{Config: ports.AgentConfig{Model: "  grok-code-fast  ", Effort: "high"}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"grok", "--no-auto-update", "--model", "grok-code-fast", "--effort", "high"}; !reflect.DeepEqual(cmd, want) {
		t.Fatalf("cmd = %#v, want %#v", cmd, want)
	}
}

func TestGetLaunchCommandDefaultPerms(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{
		Prompt: "fix it",
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	want := []string{"grok", "--no-auto-update"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("cmd = %#v, want %#v", cmd, want)
	}
	if strings.Contains(strings.Join(cmd, " "), "permission-mode") {
		t.Fatal("should not have --permission-mode for default perms")
	}
	assertNoPromptFlag(t, cmd)
}

func TestGetLaunchCommandAcceptEdits(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{
		Prompt:      "refactor auth",
		Permissions: ports.PermissionModeAcceptEdits,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	want := []string{"grok", "--no-auto-update", "--permission-mode", "acceptEdits"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("cmd = %#v, want %#v", cmd, want)
	}
	assertNoPromptFlag(t, cmd)
}

func TestGetLaunchCommandAuto(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{
		Prompt:      "ship it",
		Permissions: ports.PermissionModeAuto,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	want := []string{"grok", "--no-auto-update", "--permission-mode", "auto"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("cmd = %#v, want %#v", cmd, want)
	}
	assertNoPromptFlag(t, cmd)
}

func TestGetLaunchCommandDoesNotPassLeadingDashPromptAsSubcommand(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{
		Prompt: "-add a health check",
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	want := []string{"grok", "--no-auto-update"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("cmd = %#v, want %#v", cmd, want)
	}
	assertNoPromptFlag(t, cmd)
}

func assertNoPromptFlag(t *testing.T, cmd []string) {
	t.Helper()
	for _, arg := range cmd {
		if arg == "-p" || arg == "--single" {
			t.Fatalf("cmd = %#v unexpectedly contains single-turn prompt flag %q", cmd, arg)
		}
	}
}

func TestGetLaunchCommandMissingSystemPromptFile(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	_, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{
		Prompt:           "fix it",
		SystemPromptFile: filepath.Join(t.TempDir(), "missing.md"),
	})
	if err == nil {
		t.Fatal("expected error for missing system prompt file")
	}
	if !strings.Contains(err.Error(), "grok: read system prompt file") {
		t.Fatalf("err = %v, want system prompt file read error", err)
	}
}

func TestGetRestoreCommand(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cmd, ok, err := plugin.GetRestoreCommand(context.Background(), ports.RestoreConfig{
		Session: ports.SessionRef{
			Metadata: map[string]string{
				ports.MetadataKeyAgentSessionID: "sess-abc123",
			},
		},
		SystemPrompt: "ao restore instructions",
		Permissions:  ports.PermissionModeBypassPermissions,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !ok {
		t.Fatal("ok=false, want true")
	}
	want := []string{"grok", "--no-auto-update", "--permission-mode", "bypassPermissions", "-r", "sess-abc123", "--rules", "ao restore instructions"}
	if !reflect.DeepEqual(cmd, want) {
		t.Fatalf("cmd = %#v, want %#v", cmd, want)
	}
	if strings.Contains(strings.Join(cmd, " "), "system-prompt-override") {
		t.Fatalf("cmd = %#v must append rules, not override Grok's system prompt", cmd)
	}
}

func TestGetRestoreCommandMapsPermissionModes(t *testing.T) {
	tests := []struct {
		name       string
		permission ports.PermissionMode
		want       []string
	}{
		{"accept edits", ports.PermissionModeAcceptEdits, []string{"grok", "--no-auto-update", "--permission-mode", "acceptEdits", "-r", "sess-abc123"}},
		{"auto", ports.PermissionModeAuto, []string{"grok", "--no-auto-update", "--permission-mode", "auto", "-r", "sess-abc123"}},
		{"bypass permissions", ports.PermissionModeBypassPermissions, []string{"grok", "--no-auto-update", "--permission-mode", "bypassPermissions", "-r", "sess-abc123"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plugin := &Plugin{resolvedBinary: "grok"}
			cmd, ok, err := plugin.GetRestoreCommand(context.Background(), ports.RestoreConfig{
				Session: ports.SessionRef{
					Metadata: map[string]string{
						ports.MetadataKeyAgentSessionID: "sess-abc123",
					},
				},
				Permissions: tt.permission,
			})
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if !ok {
				t.Fatal("ok=false, want true")
			}
			if !reflect.DeepEqual(cmd, tt.want) {
				t.Fatalf("cmd = %#v, want %#v", cmd, tt.want)
			}
		})
	}
}

func TestGetRestoreCommandNoID(t *testing.T) {
	tests := []struct {
		name string
		ref  ports.SessionRef
	}{
		{"empty metadata", ports.SessionRef{Metadata: map[string]string{}}},
		{"blank agent session metadata", ports.SessionRef{Metadata: map[string]string{ports.MetadataKeyAgentSessionID: "   "}}},
		{"ao session id only", ports.SessionRef{ID: "ao-7"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plugin := &Plugin{resolvedBinary: "grok"}
			cmd, ok, err := plugin.GetRestoreCommand(context.Background(), ports.RestoreConfig{
				Session: tt.ref,
			})
			if err != nil {
				t.Fatalf("err: %v", err)
			}
			if ok {
				t.Fatal("ok=true with no agentSessionId, want false")
			}
			if cmd != nil {
				t.Fatalf("cmd = %#v, want nil", cmd)
			}
		})
	}
}

func TestSessionInfoReadsHookMetadata(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	info, ok, err := plugin.SessionInfo(context.Background(), ports.SessionRef{
		Metadata: map[string]string{
			ports.MetadataKeyAgentSessionID: "grok-ses-1",
			ports.MetadataKeyTitle:          "Fix login redirect",
			ports.MetadataKeySummary:        "Updated the auth callback and tests.",
		},
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !ok {
		t.Fatal("ok=false, want true")
	}
	if info.AgentSessionID != "grok-ses-1" {
		t.Fatalf("AgentSessionID = %q, want grok-ses-1", info.AgentSessionID)
	}
	if info.Title != "Fix login redirect" {
		t.Fatalf("Title = %q", info.Title)
	}
	if info.Summary != "Updated the auth callback and tests." {
		t.Fatalf("Summary = %q", info.Summary)
	}
}

func TestSessionInfoFalseWhenNoHookMetadata(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	info, ok, err := plugin.SessionInfo(context.Background(), ports.SessionRef{
		Metadata: map[string]string{},
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if ok {
		t.Fatalf("ok=true with empty metadata, want false")
	}
	if !reflect.DeepEqual(info, ports.SessionInfo{}) {
		t.Fatalf("info = %#v, want zero", info)
	}
}

func TestGetAgentHooksOwnsGrokHookFile(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	ctx := context.Background()
	ws := t.TempDir()
	path := filepath.Join(ws, ".grok", "hooks", "ao.json")
	for range 2 { // installing again must not duplicate
		if err := plugin.GetAgentHooks(ctx, ports.WorkspaceHookConfig{WorkspacePath: ws, SessionID: "grok-1"}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Hooks map[string][]hooksjson.MatcherGroup `json:"hooks"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Hooks) != len(grokManagedHooks) {
		t.Fatalf("installed events = %d, want %d: %s", len(config.Hooks), len(grokManagedHooks), data)
	}
	for _, spec := range grokManagedHooks {
		groups := config.Hooks[spec.Event]
		if len(groups) != 1 || groups[0].Matcher != nil || len(groups[0].Hooks) != 1 || groups[0].Hooks[0].Command != spec.Command {
			t.Errorf("%s = %+v, want one unmatched %q", spec.Event, groups, spec.Command)
		}
	}
	if _, err := os.Stat(filepath.Join(ws, ".claude")); !os.IsNotExist(err) {
		t.Errorf("Claude settings touched: %v", err)
	}
	if ignored, err := os.ReadFile(filepath.Join(ws, ".grok", "hooks", ".gitignore")); err != nil || !strings.Contains(string(ignored), "/ao.json") {
		t.Errorf("hook file is not ignored: %q, %v", ignored, err)
	}
	if installed, err := plugin.AreHooksInstalled(ctx, ws); err != nil || !installed {
		t.Fatalf("AreHooksInstalled = (%v, %v)", installed, err)
	}
	if err := plugin.UninstallHooks(ctx, ws); err != nil {
		t.Fatal(err)
	}
	if installed, err := plugin.AreHooksInstalled(ctx, ws); err != nil || installed {
		t.Fatalf("AreHooksInstalled after uninstall = (%v, %v)", installed, err)
	}
}

// The prompt file is longer than tmux accepts in a launch command, so the
// launched process reads it. A stand-in binary records what Grok receives.
func TestLaunchReadsLongRulesFromPromptFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the POSIX launcher is not used on Windows")
	}
	dir := t.TempDir()
	rules := "--first line\n" + strings.Repeat("it's $HOME \"quoted\" ", 2000) + "end"
	file, binary := filepath.Join(dir, "system.md"), filepath.Join(dir, "grok")
	if err := os.WriteFile(file, []byte(rules+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s\\0' \"$@\"\n"), 0o700); err != nil { //nolint:gosec // test executable
		t.Fatal(err)
	}
	plugin := &Plugin{resolvedBinary: binary}
	launch, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{SystemPrompt: rules, SystemPromptFile: file})
	if err != nil {
		t.Fatal(err)
	}
	restore, ok, err := plugin.GetRestoreCommand(context.Background(), ports.RestoreConfig{
		SystemPrompt: rules, SystemPromptFile: file,
		Session: ports.SessionRef{Metadata: map[string]string{ports.MetadataKeyAgentSessionID: "native-1"}},
	})
	if err != nil || !ok {
		t.Fatalf("GetRestoreCommand = (%v, %v)", ok, err)
	}
	for _, tc := range []struct{ argv, want []string }{
		{launch, []string{"--no-auto-update", "--rules", rules}},
		{restore, []string{"--no-auto-update", "-r", "native-1", "--rules", rules}},
	} {
		if size := len(strings.Join(tc.argv, " ")); size > 4096 {
			t.Fatalf("launch command is %d bytes", size)
		}
		out, err := exec.Command(tc.argv[0], tc.argv[1:]...).Output() //nolint:forbidigo,gosec // runs the generated launcher
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("Grok received %d args, want %d", len(got), len(tc.want))
		}
	}
}

func TestStandingInstructionsOverTheArgumentLimitAreRefused(t *testing.T) {
	plugin := &Plugin{resolvedBinary: "grok"}
	cfg := ports.LaunchConfig{SystemPrompt: strings.Repeat("x", maxRulesBytes)}
	if _, err := plugin.GetLaunchCommand(context.Background(), cfg); err == nil {
		t.Error("launch accepted oversized instructions")
	}
	if err := plugin.ValidatePromptTransport(context.Background(), cfg, domain.SessionModeTUI); err == nil {
		t.Error("terminal preflight accepted oversized instructions")
	}
	if err := plugin.ValidatePromptTransport(context.Background(), cfg, domain.SessionModeChat); err != nil {
		t.Errorf("Chat preflight = %v", err)
	}
}

// An npm-installed Grok is a `#!/usr/bin/env node` script, and the daemon PATH
// may have no Node. AO finds one for the launch from the binary it runs.
func TestPromptFileLaunchKeepsNodeShimRunnable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("npm env-node launcher is Unix-specific")
	}
	home, dir := t.TempDir(), t.TempDir()
	nodeDir := filepath.Join(home, ".nvm", "versions", "node", "v22.11.0", "bin")
	binary, file := filepath.Join(dir, "bin", "grok"), filepath.Join(dir, "system.md")
	for path, body := range map[string]string{
		filepath.Join(nodeDir, "node"): "#!/bin/sh\necho node ran \"$1\"\n",
		binary:                         "#!/usr/bin/env node\n",
		file:                           "standing instructions\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o700); err != nil { //nolint:gosec // test executables
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	plugin := &Plugin{resolvedBinary: binary}
	launch, err := plugin.GetLaunchCommand(context.Background(), ports.LaunchConfig{SystemPromptFile: file})
	if err != nil {
		t.Fatal(err)
	}
	restore, _, err := plugin.GetRestoreCommand(context.Background(), ports.RestoreConfig{
		SystemPromptFile: file, Session: ports.SessionRef{Metadata: map[string]string{ports.MetadataKeyAgentSessionID: "native-1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The daemon PATH: a private directory with only the tools the launcher uses.
	tools := t.TempDir()
	for _, tool := range []string{"cat", "env", "sh"} {
		path, err := exec.LookPath(tool)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(tools, tool)); err != nil {
			t.Fatal(err)
		}
	}
	for name, argv := range map[string][]string{"launch": launch, "restore": restore} {
		env := map[string]string{"PATH": tools}
		noNode := func(string) (string, error) { return "", exec.ErrNotFound }
		agentlaunch.AugmentRuntimePATHForLaunchBinary(context.Background(), env, argv, noNode, "")
		cmd := exec.Command(argv[0], argv[1:]...) //nolint:forbidigo,gosec // runs the generated launcher
		cmd.Env = []string{"PATH=" + env["PATH"]}
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "node ran "+binary {
			t.Errorf("%s with PATH %q = %q, %v", name, env["PATH"], out, err)
		}
	}
}

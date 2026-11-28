package agentauth

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/shellterm"
)

func TestStartRejectsUnstartablePlans(t *testing.T) {
	t.Parallel()

	opener := &recordingTerminalOpener{}
	svc := New(foundExecutables(nil), opener)

	cases := []struct {
		name    string
		agentID string
		code    string
	}{
		{name: "unknown target", agentID: "not-a-harness", code: "AGENT_AUTH_TARGET_UNKNOWN"},
		{name: "unavailable command", agentID: "codex", code: "AGENT_AUTH_UNAVAILABLE"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.Start(context.Background(), tc.agentID)
			var apiErr *apierr.Error
			if !errors.As(err, &apiErr) || apiErr.Kind != apierr.KindInvalid || apiErr.Code != tc.code {
				t.Fatalf("Start(%q) error = %#v, want invalid %s", tc.agentID, err, tc.code)
			}
		})
	}
	if opener.calls != 0 {
		t.Fatalf("OpenCommandTerminal calls = %d, want 0", opener.calls)
	}
}

func TestStartOpensResolvedPlanAndReturnsSafeTerminal(t *testing.T) {
	t.Parallel()

	terminal := shellterm.ShellTerminal{HandleID: "shellterm-123", Title: "Set up Qwen"}
	opener := &recordingTerminalOpener{terminal: terminal}
	svc := New(foundExecutable("qwen"), opener)

	got, err := svc.Start(context.Background(), "qwen")
	if err != nil {
		t.Fatalf("Start(qwen): %v", err)
	}
	if opener.calls != 1 {
		t.Fatalf("OpenCommandTerminal calls = %d, want 1", opener.calls)
	}
	wantInput := shellterm.OpenCommandTerminalInput{
		Owner: "agentauth:qwen",
		Argv:  []string{"/test/bin/qwen"},
		Title: "Set up Qwen",
	}
	if !reflect.DeepEqual(opener.input, wantInput) {
		t.Fatalf("OpenCommandTerminal input = %#v, want %#v", opener.input, wantInput)
	}
	if got.AgentID != "qwen" || got.Action != ActionSetup || got.Guidance != "Select Open setup after Qwen finishes starting to configure a model provider" || got.TerminalInput != qwenAuthInput || got.Terminal != terminal {
		t.Fatalf("Start(qwen) = %#v, want display-safe Qwen result with terminal %#v", got, terminal)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "argv") || strings.Contains(string(data), "initialInput") {
		t.Fatalf("Start(qwen) serialized trusted terminal input: %s", data)
	}
}

func TestStartGeminiInjectsAuthWhenEditorIsReady(t *testing.T) {
	t.Parallel()

	opener := &recordingTerminalOpener{}
	svc := New(foundExecutable("gemini"), opener)

	got, err := svc.Start(context.Background(), "gemini")
	if err != nil {
		t.Fatalf("Start(gemini): %v", err)
	}
	wantInput := shellterm.OpenCommandTerminalInput{
		Owner: "agentauth:gemini",
		Argv:  []string{"/test/bin/gemini"},
		Title: "Set up Gemini CLI",
		InitialInputReadyStates: []shellterm.InitialInputReadyState{
			{Text: "How would you like to authenticate for this project?", SkipInput: true},
			{
				Text:            "Type your message or @path/to/file",
				RawPrefix:       "/auth",
				SubmitReadyText: "Manage authentication",
			},
		},
	}
	if !reflect.DeepEqual(opener.input, wantInput) {
		t.Fatalf("OpenCommandTerminal input = %#v, want %#v", opener.input, wantInput)
	}
	if got.TerminalInput != "" {
		t.Fatalf("Start(gemini) terminal input = %q, want none so setup is not held behind a button", got.TerminalInput)
	}
}

func TestGeminiReadyStateMatchesRenderedEditor(t *testing.T) {
	t.Parallel()

	readyStates := planByAgentID["gemini"].initialInputReadyStates
	if got := shellterm.MatchInitialInputReadyState("Gemini CLI v0.63.0\nAuthenticated with gemini-api-key /auth", readyStates); got != nil {
		t.Fatalf("startup banner matched before editor was ready: %#v", got)
	}
	if got := shellterm.MatchInitialInputReadyState("Type your message or @path/to/file", readyStates); got == nil || got.SkipInput {
		t.Fatal("rendered Gemini editor did not match its ready state")
	}
}

func TestGeminiReadyStateSkipsOpenAuthDialog(t *testing.T) {
	t.Parallel()

	// The picker wins even when scrollback still contains the editor marker.
	output := "Type your message or @path/to/file\nGet started\nHow would you like to authenticate for this project?"
	got := shellterm.MatchInitialInputReadyState(output, planByAgentID["gemini"].initialInputReadyStates)
	if got == nil || !got.SkipInput {
		t.Fatalf("open Gemini auth dialog = %#v, want skip input", got)
	}
}

func TestStartFallsBackToAgentResolvedBinaryOutsidePATH(t *testing.T) {
	t.Parallel()

	opener := &recordingTerminalOpener{}
	resolver := managedExecutableResolver{agentID: "claude-code", path: "/Users/test/.claude/local/claude"}
	svc := NewWithAgentResolver(resolver, resolver, opener, "")
	svc.selfExecutable = func() (string, error) { return "/Applications/AO.app/Contents/MacOS/ao", nil }

	_, err := svc.Start(context.Background(), "claude-code")
	if err != nil {
		t.Fatalf("Start(claude-code): %v", err)
	}
	if got := opener.input.Argv; !reflect.DeepEqual(got, []string{"/Applications/AO.app/Contents/MacOS/ao", "claude-login", "--executable", "/Users/test/.claude/local/claude"}) {
		t.Fatalf("terminal argv = %#v, want trusted Claude login menu with adapter-resolved binary", got)
	}
}

func TestStartOpensCodexLoginMethodMenu(t *testing.T) {
	t.Parallel()

	opener := &recordingTerminalOpener{}
	resolver := managedExecutableResolver{agentID: "codex", path: "/managed/bin/codex"}
	svc := NewWithAgentResolver(resolver, resolver, opener, "")
	svc.selfExecutable = func() (string, error) { return "/Applications/AO.app/Contents/MacOS/ao", nil }

	_, err := svc.Start(context.Background(), "codex")
	if err != nil {
		t.Fatalf("Start(codex): %v", err)
	}
	want := []string{"/Applications/AO.app/Contents/MacOS/ao", "codex-login", "--executable", "/managed/bin/codex", "--use-default-credential-store"}
	if got := opener.input.Argv; !reflect.DeepEqual(got, want) {
		t.Fatalf("terminal argv = %#v, want trusted Codex login menu", got)
	}
}

func TestStartPinsClaudeDataDirectoryAcrossAuthWorkspaceChange(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("AO_DATA_DIR", "data")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	opener := &recordingTerminalOpener{}
	svc := NewWithAgentResolver(foundExecutable("claude"), nil, opener, cfg.DataDir)
	svc.selfExecutable = func() (string, error) { return "/managed/bin/ao", nil }
	if _, err := svc.Start(context.Background(), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if got := opener.input.Env["AO_DATA_DIR"]; got != cfg.DataDir || !filepath.IsAbs(got) {
		t.Fatalf("launcher data directory = %q, want absolute %q", got, cfg.DataDir)
	}
	// Reproduce the launcher's cwd and inherited environment without starting
	// a process. The login command uses config.Load to find its token file.
	authWorkspace := filepath.Join(cfg.DataDir, "auth-workspace", "shellterm-test")
	if err := os.MkdirAll(authWorkspace, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir(authWorkspace)
	t.Setenv("AO_DATA_DIR", opener.input.Env["AO_DATA_DIR"])
	launcherConfig, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if launcherConfig.DataDir != cfg.DataDir {
		t.Fatalf("launcher resolved %q, want daemon root %q", launcherConfig.DataDir, cfg.DataDir)
	}
}

func TestStartPrefersAdapterResolvedBinaryOverGenericPATHMatch(t *testing.T) {
	t.Parallel()

	opener := &recordingTerminalOpener{}
	resolver := managedExecutableResolver{agentID: "grok", path: "/validated/xai/grok"}
	svc := NewWithAgentResolver(foundExecutable("grok"), resolver, opener, "")

	_, err := svc.Start(context.Background(), "grok")
	if err != nil {
		t.Fatalf("Start(grok): %v", err)
	}
	if got := opener.input.Argv; !reflect.DeepEqual(got, []string{"/validated/xai/grok", "login"}) {
		t.Fatalf("terminal argv = %#v, want adapter-validated Grok binary", got)
	}
}

func TestStartPreparesKimiAuthWorkspaceWithSeededTrust(t *testing.T) {
	// Not parallel: isolates HOME/KIMI_CODE_HOME so the kimi adapter's trust
	// seed lands in a throwaway home instead of the developer's real one.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("KIMI_CODE_HOME", "")

	dataDir := t.TempDir()
	opener := &recordingTerminalOpener{}
	svc := NewWithAgentResolver(foundExecutable("kimi"), nil, opener, dataDir)

	if _, err := svc.Start(context.Background(), "kimi"); err != nil {
		t.Fatalf("Start(kimi): %v", err)
	}
	wantDir := filepath.Join(dataDir, "auth-workspace", "kimi")
	if opener.input.WorkingDir != wantDir {
		t.Fatalf("terminal working dir = %q, want %q", opener.input.WorkingDir, wantDir)
	}
	if got := opener.input.Argv; !reflect.DeepEqual(got, []string{"/test/bin/kimi"}) {
		t.Fatalf("terminal argv = %#v, want kimi TUI launch", got)
	}
	if opener.input.InitialInput != "/login" {
		t.Fatalf("initial input = %q, want automatic /login injection", opener.input.InitialInput)
	}
	if got := opener.input.InitialInputReadyStates; !reflect.DeepEqual(got, []shellterm.InitialInputReadyState{{Text: "Run /login or /provider to get started."}}) {
		t.Fatalf("initial input ready states = %#v, want Kimi unauthenticated ready message", got)
	}
	matches, err := filepath.Glob(filepath.Join(home, ".kimi-code", "workspace-trust", "wd_*"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("seeded trust records = %v (err %v), want exactly one", matches, err)
	}
	data, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read trust record: %v", err)
	}
	var trust struct {
		Root string `json:"root"`
	}
	if err := json.Unmarshal(data, &trust); err != nil || filepath.Clean(trust.Root) != filepath.Clean(wantDir) {
		t.Fatalf("trust record = %s, want root %q", data, wantDir)
	}
}

func TestStartPreparesCopilotAuthWorkspaceWithSeededTrust(t *testing.T) {
	// Not parallel: isolates HOME/COPILOT_HOME so the copilot adapter's trust
	// seed lands in a throwaway home instead of the developer's real one.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("COPILOT_HOME", "")

	dataDir := t.TempDir()
	opener := &recordingTerminalOpener{}
	svc := NewWithAgentResolver(foundExecutable("copilot"), nil, opener, dataDir)

	if _, err := svc.Start(context.Background(), "copilot"); err != nil {
		t.Fatalf("Start(copilot): %v", err)
	}
	wantDir := filepath.Join(dataDir, "auth-workspace", "copilot")
	if opener.input.WorkingDir != wantDir {
		t.Fatalf("terminal working dir = %q, want %q", opener.input.WorkingDir, wantDir)
	}
	if got := opener.input.Argv; !reflect.DeepEqual(got, []string{"/test/bin/copilot"}) {
		t.Fatalf("terminal argv = %#v, want copilot TUI launch", got)
	}
	if opener.input.InitialInput != "/login" {
		t.Fatalf("initial input = %q, want automatic /login injection", opener.input.InitialInput)
	}
	if got := opener.input.InitialInputReadyStates; !reflect.DeepEqual(got, []shellterm.InitialInputReadyState{{Text: "/ commands"}}) {
		t.Fatalf("initial input ready states = %#v, want Copilot composer footer", got)
	}
	if !opener.input.SendInitialInputOnReadyTimeout {
		t.Fatal("Copilot login does not fall back to /login after a slow startup")
	}
	data, err := os.ReadFile(filepath.Join(home, ".copilot", "config.json"))
	if err != nil {
		t.Fatalf("read copilot config: %v", err)
	}
	realDir := wantDir
	if resolved, err := filepath.EvalSymlinks(wantDir); err == nil {
		realDir = resolved
	}
	encodedDir, err := json.Marshal(realDir)
	if err != nil || !strings.Contains(string(data), string(encodedDir)) {
		t.Fatalf("copilot config = %s, want trusted folder %q", data, realDir)
	}
}

type recordingTerminalOpener struct {
	calls    int
	input    shellterm.OpenCommandTerminalInput
	terminal shellterm.ShellTerminal
	alive    bool
	probeErr error
	listErr  error
}

type managedExecutableResolver struct {
	agentID string
	path    string
}

func (m managedExecutableResolver) LookPath(string) (string, error) {
	return "", errors.New("not found on PATH")
}

func (m managedExecutableResolver) ResolveAgentBinary(_ context.Context, agentID string) (string, error) {
	if agentID != m.agentID {
		return "", errors.New("unknown agent")
	}
	return m.path, nil
}

func foundExecutable(executable string) ExecutableFinder {
	return executableFinderFunc(func(name string) (string, error) {
		if name != executable {
			return "", errors.New("not found")
		}
		return "/test/bin/" + executable, nil
	})
}

func (o *recordingTerminalOpener) OpenCommandTerminal(_ context.Context, in shellterm.OpenCommandTerminalInput) (shellterm.ShellTerminal, error) {
	o.calls++
	o.input = in
	return o.terminal, nil
}

func (o *recordingTerminalOpener) IsShellTerminalChildAlive(context.Context, string) (bool, error) {
	return o.alive, o.probeErr
}

func (o *recordingTerminalOpener) CommandTerminalHandles(_ context.Context, owner string) ([]string, error) {
	if o.listErr != nil {
		return nil, o.listErr
	}
	if o.calls > 0 && o.input.Owner == owner && o.terminal.HandleID != "" {
		return []string{o.terminal.HandleID}, nil
	}
	return nil, nil
}

func TestLogoutUsesAdapterExecutableAndNeverLoginLauncher(t *testing.T) {
	for _, tc := range []struct {
		agent string
		args  []string
	}{
		{"claude-code", []string{"auth", "logout"}},
		{"codex", []string{"logout"}},
		{"opencode", []string{"auth", "logout"}},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			opener := &recordingTerminalOpener{terminal: shellterm.ShellTerminal{HandleID: "logout-terminal"}}
			resolver := managedExecutableResolver{agentID: tc.agent, path: "/managed/agent"}
			svc := NewWithAgentResolver(nil, resolver, opener, "")
			result, err := svc.Logout(context.Background(), tc.agent)
			if err != nil {
				t.Fatal(err)
			}
			want := append([]string{"/managed/agent"}, tc.args...)
			if !reflect.DeepEqual(opener.input.Argv, want) {
				t.Fatalf("argv = %v, want %v", opener.input.Argv, want)
			}
			if result.Action != "logout" || result.Terminal.HandleID != "logout-terminal" || result.TerminalInput != "" || opener.input.InitialInput != "" {
				t.Fatalf("unexpected logout: %+v, input %+v", result, opener.input)
			}
		})
	}
}

func TestLogoutRejectsUnknownUnsupportedAndMissingExecutable(t *testing.T) {
	for _, tc := range []struct{ agent, code string }{
		{"not-a-harness", "AGENT_AUTH_TARGET_UNKNOWN"},
		{"qwen", "AGENT_LOGOUT_UNSUPPORTED"},
		{"codex", "AGENT_AUTH_UNAVAILABLE"},
	} {
		t.Run(tc.agent, func(t *testing.T) {
			opener := &recordingTerminalOpener{}
			_, err := New(foundExecutables(nil), opener).Logout(context.Background(), tc.agent)
			var apiErr *apierr.Error
			if !errors.As(err, &apiErr) || apiErr.Code != tc.code {
				t.Fatalf("error = %v, want %s", err, tc.code)
			}
			if opener.calls != 0 {
				t.Fatal("rejected logout opened a terminal")
			}
		})
	}
}

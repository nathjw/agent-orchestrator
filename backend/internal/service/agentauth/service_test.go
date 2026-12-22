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
	root := t.TempDir()
	t.Setenv("XDG_DATA_HOME", root)

	terminal := shellterm.ShellTerminal{HandleID: "shellterm-123", Title: "Log in to OpenCode"}
	opener := &recordingTerminalOpener{terminal: terminal}
	svc := New(foundExecutable("opencode"), opener)

	got, err := svc.Start(context.Background(), "opencode-v2")
	if err != nil {
		t.Fatalf("Start(opencode): %v", err)
	}
	if opener.calls != 1 {
		t.Fatalf("OpenCommandTerminal calls = %d, want 1", opener.calls)
	}
	wantInput := shellterm.OpenCommandTerminalInput{
		Owner: "agentauth:opencode-v2",
		Env:   map[string]string{"XDG_DATA_HOME": filepath.Join(root, "opencode-v2-home")},
		Argv:  []string{"/test/bin/opencode", "auth", "login"},
		Title: "Log in to OpenCode",
	}
	if !reflect.DeepEqual(opener.input, wantInput) {
		t.Fatalf("OpenCommandTerminal input = %#v, want %#v", opener.input, wantInput)
	}
	if got.AgentID != "opencode-v2" || got.Action != ActionLogin || got.Guidance != "Native provider chooser" || got.Terminal != terminal {
		t.Fatalf("Start(opencode) = %#v, want display-safe OpenCode result with terminal %#v", got, terminal)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "argv") || strings.Contains(string(data), "initialInput") {
		t.Fatalf("Start(opencode) serialized trusted terminal input: %s", data)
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
	resolver := managedExecutableResolver{agentID: "opencode-v2", path: "/validated/opencode"}
	svc := NewWithAgentResolver(foundExecutable("opencode"), resolver, opener, "")

	_, err := svc.Start(context.Background(), "opencode-v2")
	if err != nil {
		t.Fatalf("Start(opencode): %v", err)
	}
	if got := opener.input.Argv; !reflect.DeepEqual(got, []string{"/validated/opencode", "auth", "login"}) {
		t.Fatalf("terminal argv = %#v, want adapter-validated OpenCode binary", got)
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
		{"opencode-v2", []string{"auth", "logout"}},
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
			if result.Action != "logout" || result.Terminal.HandleID != "logout-terminal" {
				t.Fatalf("unexpected logout: %+v, input %+v", result, opener.input)
			}
		})
	}
}

func TestLogoutRejectsUnknownUnsupportedAndMissingExecutable(t *testing.T) {
	for _, tc := range []struct{ agent, code string }{
		{"not-a-harness", "AGENT_AUTH_TARGET_UNKNOWN"},
		{"deepseek-harness", "AGENT_LOGOUT_UNSUPPORTED"},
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

package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
	"github.com/aoagents/agent-orchestrator/backend/pkg/agentcreds"
	"github.com/google/uuid"
)

func TestFreshClaudeCLI(t *testing.T) {
	if os.Getenv("AO_TEST_FRESH_CLAUDE") != "1" {
		t.Skip("opt in with AO_TEST_FRESH_CLAUDE=1 and a disposable Linux host")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	binary, err := ResolveClaudeBinary(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat("/etc/claude-code"); !os.IsNotExist(err) {
		t.Skip("managed host")
	}
	f := Fresh{binary, "fake-key", "claude-sonnet-4-6", "default"}
	path := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(path, []byte("DENIED_FILE_MARKER"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AO_CLI_TOKEN", "DENIED_TOKEN_MARKER")
	denied := filepath.Join(t.TempDir(), "denied.txt")
	for _, marker := range []string{"LEFT_MARKER", "RIGHT_MARKER", "TOOL_MARKER"} {
		data, _ := json.Marshal(map[string]string{"input": marker + " read @" + path})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			var req struct {
				Model    string
				Tools    []any
				Messages []any
			}
			if json.Unmarshal(b, &req) != nil || req.Model != f.model || len(req.Tools) != 0 || len(req.Messages) != 1 || !strings.Contains(string(b), marker) || strings.Contains(string(b), "DENIED_") || strings.Count(string(b), "_MARKER") != 1 {
				t.Errorf("unexpected Claude request %s", r.URL.Path)
				http.Error(w, "invalid", 400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			events := []string{
				`{"type":"message_start","message":{"id":"msg_trial","type":"message","role":"assistant","content":[],"model":"claude-sonnet-4-6","stop_reason":null,"usage":{"input_tokens":13,"output_tokens":1}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"{\"content\":\"trial\"}"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":7}}`,
				`{"type":"message_stop"}`,
			}
			if marker == "TOOL_MARKER" {
				input, _ := json.Marshal(map[string]string{"file_path": denied, "content": "must not be written"})
				events[1] = `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_trial","name":"Write","input":{}}}`
				events[2] = fmt.Sprintf(`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":%q}}`, input)
				events[4] = strings.Replace(events[4], "end_turn", "tool_use", 1)
			}
			for _, s := range events {
				var e struct{ Type string }
				_ = json.Unmarshal([]byte(s), &e)
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.Type, s)
			}
		}))
		id := uuid.NewString()
		cmd := f.command(ctx, t.TempDir(), id, "Return one JSON object", data)
		cmd.Env = append(cmd.Env, "ANTHROPIC_BASE_URL="+srv.URL)
		out, err := f.run(cmd, id)
		srv.Close()
		if marker == "TOOL_MARKER" {
			if _, statErr := os.Stat(denied); !os.IsNotExist(statErr) || err != nil || !out.Invalid {
				t.Fatalf("unexpected tool outcome %+v %v", out, err)
			}
			continue
		}
		if err != nil || out.Invalid || out.Content != `{"content":"trial"}` || out.Input == nil || out.Output == nil || *out.Input != 13 || *out.Output != 7 || out.USD == nil {
			t.Fatalf("reply %+v %v", out, err)
		}
		t.Logf("CLI returned structured JSON, %d input, %d output, $%g", *out.Input, *out.Output, *out.USD)
	}
}

func TestFreshProfileAndExecutionBoundary(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux profile")
	}
	if _, err := os.Stat("/etc/claude-code"); !os.IsNotExist(err) {
		t.Skip("managed host")
	}
	for _, k := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL"} {
		t.Setenv(k, "")
	}
	t.Setenv("ANTHROPIC_API_KEY", "trial-key")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho '2.1.332 (Claude Code)'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const model = "claude-sonnet-4-6"
	cred, _ := agentcreds.ResolveLocal(t.Context(), agentcreds.ProviderFirstParty, agentcreds.ResolveOptions{DisableStoredCredentials: true})
	claudeAuthCache.put(agentcreds.Result{Provider: cred.Provider, Fingerprint: cred.Fingerprint(), State: agentcreds.StateValid, Models: []agentcreds.Model{{ID: model, Efforts: []string{"high"}}}})
	t.Cleanup(claudeAuthCache.invalidate)
	f, pin, err := ResolveFresh(t.Context(), model, "high")
	if err != nil || pin == "" || strings.Contains(pin, "trial-key") {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{model, "low"}, {"default", "default"}, {"claude-unlisted", "default"}} {
		if _, _, err := ResolveFresh(t.Context(), pair[0], pair[1]); err == nil {
			t.Fatal(pair)
		}
	}
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "unavailable")
	if _, _, err := ResolveFresh(t.Context(), model, "high"); err == nil {
		t.Fatal("substituted account")
	}
	t.Setenv("ANTHROPIC_BASE_URL", "https://example.invalid")
	if _, _, err := ResolveFresh(t.Context(), model, "high"); err == nil {
		t.Fatal("substituted provider")
	}
	t.Setenv("AO_CLI_TOKEN", "private")
	t.Setenv("AO_SESSION_ID", "private")
	empty := t.TempDir()
	cmd := f.command(t.Context(), empty, "trial", "fixed", []byte(`{"value":"@/private"}`))
	if cmd.Dir != empty || strings.Contains(strings.Join(cmd.Env, " "), "private") || strings.Contains(strings.Join(cmd.Args, " "), "trial-key") {
		t.Fatal("inherited task environment")
	}
	for _, flag := range []string{"--bare", "--safe-mode", "--no-session-persistence", "--strict-mcp-config", "--disable-slash-commands"} {
		if !slices.Contains(cmd.Args, flag) {
			t.Fatal(flag)
		}
	}
	if i := slices.Index(cmd.Args, "--tools"); i < 0 || cmd.Args[i+1] != "" {
		t.Fatal("tools enabled")
	}
	data, err := io.ReadAll(cmd.Stdin)
	if err != nil || strings.Contains(string(data), "@") {
		t.Fatal("file inclusion enabled")
	}
}

func TestFreshWithholdsProbeKey(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux profile")
	}
	if _, err := os.Stat("/etc/claude-code"); !os.IsNotExist(err) {
		t.Skip("managed host")
	}
	for _, k := range []string{"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_BASE_URL"} {
		t.Setenv(k, "")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\necho '2.1.332 (Claude Code)'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	const name = "ANTHROPIC_API_KEY"
	const model = "claude-sonnet-4-6"
	previous := claudeValidator
	t.Cleanup(func() { claudeValidator = previous; claudeAuthCache.invalidate() })
	claudeValidator = func() *agentcreds.Validator {
		return agentcreds.New(&http.Client{Transport: claudeTestTransport(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("x-api-key") != "operator" {
				t.Error("model probe used an unclaimed key")
			}
			return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"data":[{"type":"model","id":"claude-sonnet-4-6","display_name":"Trial"}]}`))}, nil
		})})
	}
	for _, key := range []string{"", "operator"} {
		t.Run("inherited-"+key, func(t *testing.T) {
			claudeAuthCache.invalidate()
			t.Setenv(name, key)
			if key == "" {
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			if err := providerkeys.ExportForProbes(name, "unclaimed"); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = providerkeys.RestoreInherited(name) })
			f, _, err := ResolveFresh(t.Context(), model, "default")
			if key == "" {
				if err == nil || f != nil {
					t.Fatal("allowed unclaimed account")
				}
			} else if err != nil || f.key != key {
				t.Fatalf("did not launch with operator account: %v", err)
			}
		})
	}
}

func TestFreshPreStartFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux profile")
	}
	f := Fresh{binary: filepath.Join(t.TempDir(), "missing")}
	good := t.TempDir()
	for _, temp := range []string{good, filepath.Join(t.TempDir(), "missing")} {
		t.Setenv("TMPDIR", temp)
		if _, err := f.Complete(t.Context(), "fixed", nil); !errors.Is(err, ErrFreshNotStarted) {
			t.Errorf("pre-start failure indistinguishable from lost acknowledgement: %v", err)
		}
	}
	f.binary = "/bin/true"
	t.Setenv("TMPDIR", good)
	if _, err := f.Complete(t.Context(), "fixed", nil); err == nil || !strings.Contains(err.Error(), "acknowledgement unavailable") {
		t.Fatal(err)
	}
}

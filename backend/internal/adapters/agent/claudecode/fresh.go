package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/providerkeys"
	"github.com/aoagents/agent-orchestrator/backend/pkg/agentcreds"
	"github.com/google/uuid"
)

// Fresh is a single-use, non-interactive profile. Authentication never
// enters a workflow snapshot, the prompt or an AO session environment.
type Fresh struct {
	binary, key, model, effort string
}

func ResolveFresh(ctx context.Context, model, effort string) (*Fresh, string, error) {
	// Managed settings can inject hooks even under --bare and --safe-mode.
	if _, err := os.Stat("/etc/claude-code"); runtime.GOOS != "linux" || !os.IsNotExist(err) {
		return nil, "", errors.New("fresh Claude Code requires Linux without managed Claude settings")
	}
	// This profile explicitly authorises the daemon's inherited API key.
	// Never probe or pin a key exported only for AO model discovery.
	opts := agentcreds.ResolveOptions{DisableStoredCredentials: true, Env: providerkeys.OperatorEnv}
	provider, ok := agentcreds.ResolveProvider("", opts)
	if !ok || provider != agentcreds.ProviderFirstParty {
		return nil, "", errors.New("fresh Claude Code requires the first-party Anthropic endpoint")
	}
	cred, ok := agentcreds.ResolveLocal(ctx, provider, opts)
	if !ok || cred.Kind != agentcreds.KindAPIKey {
		return nil, "", errors.New("fresh Claude Code requires ANTHROPIC_API_KEY as the selected account")
	}
	binary, err := ResolveClaudeBinary(ctx)
	if err != nil {
		return nil, "", errors.New("Claude Code is unavailable")
	}
	binary, err = filepath.EvalSymlinks(binary)
	if err != nil || !filepath.IsAbs(binary) {
		return nil, "", errors.New("cannot pin Claude Code binary")
	}
	version, ok := InstalledVersion(ctx, binary)
	v, _ := parseCLIVersion(version)
	if !ok || v.less(cliVersion{2, 1, 332}) {
		return nil, "", errors.New("fresh Claude Code requires version 2.1.332 or later")
	}
	if required, tooNew := DefaultModelVersionRequirements().tooNew(model, v); tooNew {
		return nil, "", errors.New(VersionTooOldMessage(version, required))
	}
	if !strings.HasPrefix(model, "claude-") {
		return nil, "", errors.New("select an explicit Claude provider model ID")
	}
	probe, cancel := context.WithTimeout(ctx, agentcreds.DefaultTimeout)
	defer cancel()
	models, err := providerModelsFor(probe, claudeProviderContext{opts: opts, provider: provider, providerOK: true, credential: cred, found: true})
	if err != nil {
		return nil, "", errors.New("cannot verify Claude account and model catalogue")
	}
	for _, m := range models {
		if m.ID == model && (effort == "default" || slices.Contains(m.Efforts, effort)) {
			return &Fresh{binary, cred.Secret, model, effort}, strings.Join([]string{binary, version, cred.Fingerprint()}, "\x00"), nil
		}
	}
	return nil, "", errors.New("Claude account does not advertise this model and effort")
}

// FreshReply contains only trusted envelope fields. A missing or incomplete
// envelope cannot establish that the provider did not accept the request.
type FreshReply struct {
	Content       string
	Invalid       bool
	Input, Output *int64
	USD           *float64
}

type boundedReply struct{ buf bytes.Buffer }

func (w *boundedReply) Write(b []byte) (int, error) {
	if w.buf.Len()+len(b) > 1<<20 {
		return 0, errors.New("reader reply too large")
	}
	return w.buf.Write(b)
}

// ErrFreshNotStarted proves no process could have submitted the turn.
var ErrFreshNotStarted = errors.New("Claude Code reader failed before start")

func (f *Fresh) Complete(ctx context.Context, system string, data []byte) (FreshReply, error) {
	dir, err := os.MkdirTemp("", "ao-reader-*")
	if err != nil {
		return FreshReply{}, fmt.Errorf("%w (cannot create isolated directory)", ErrFreshNotStarted)
	}
	defer os.RemoveAll(dir)
	id := uuid.NewString()
	return f.run(f.command(ctx, dir, id, system, data), id)
}

func (f *Fresh) command(ctx context.Context, dir, id, system string, data []byte) *exec.Cmd {

	args := []string{
		"--print", "--bare", "--safe-mode", "--setting-sources", "",
		"--tools", "", "--strict-mcp-config", "--disable-slash-commands", "--no-chrome",
		"--no-session-persistence", "--session-id", id, "--max-turns", "1",
		"--model", f.model, "--output-format", "json", "--system-prompt", system,
	}
	if f.effort != "default" {
		args = append(args, "--effort", f.effort)
	}
	cmd := exec.CommandContext(ctx, f.binary, args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "CLAUDE_CONFIG_DIR=" + dir, "ANTHROPIC_API_KEY=" + f.key, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "API_MAX_RETRIES=0"}

	// Never allow file mention expansion, even inside an untrusted JSON string.
	cmd.Stdin = bytes.NewReader(bytes.ReplaceAll(data, []byte("@"), []byte(`\u0040`)))
	return cmd
}

func (f *Fresh) run(cmd *exec.Cmd, id string) (FreshReply, error) {
	var stdout boundedReply
	cmd.Stdout = &stdout
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return FreshReply{}, fmt.Errorf("%w (cannot launch pinned executable)", ErrFreshNotStarted)
	}
	err := cmd.Wait()
	var result struct {
		Type, Subtype, Result string
		Session               string   `json:"session_id"`
		Error                 bool     `json:"is_error"`
		Cost                  *float64 `json:"total_cost_usd"`
		Usage                 struct {
			Input  *int64 `json:"input_tokens"`
			Output *int64 `json:"output_tokens"`
		}
		Models map[string]json.RawMessage `json:"modelUsage"`
	}
	if json.Unmarshal(stdout.buf.Bytes(), &result) != nil || result.Type != "result" || result.Session != id {
		return FreshReply{}, errors.New("Claude Code reader acknowledgement unavailable")
	}
	_, matched := result.Models[f.model]
	out := FreshReply{USD: result.Cost, Input: result.Usage.Input, Output: result.Usage.Output}
	if err != nil || result.Error || result.Subtype != "success" || !matched || len(result.Models) != 1 {
		out.Invalid = true
		return out, nil
	}
	out.Content = result.Result
	return out, nil
}

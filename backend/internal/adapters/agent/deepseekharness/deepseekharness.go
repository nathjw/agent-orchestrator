// Package deepseekharness implements DeepSeek Harness discovery and launch.
// Chat and the AO terminal bridge both drive the installed `dsh --profile acp`
// process. They share its persisted UUID, model choices and literal efforts.
// The bridge reports native identity/activity through AO's launch-fenced hooks;
// it is an interactive ACP client, not an embedded shell or a provider TUI.
// Native history and workspace copies use DSH's own persistence library.
//
// The original one-shot headless argv/settings helpers are retained below with
// their provider-contract tests to keep the upstream merge seam explicit.
package deepseekharness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/agentbase"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/binaryutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const adapterID = "deepseek-harness"

// headlessProfile is the shipped DeepSeek Harness profile that answers a single
// task and exits.
const headlessProfile = "headless"

// stdioTaskLiteral is the task text DeepSeek Harness treats as "read the task
// from stdin" rather than as a prompt.
const stdioTaskLiteral = "-"

// Plugin is the DeepSeek Harness agent adapter. It is safe for concurrent use;
// the binary path is resolved once and cached under binaryMu.
type Plugin struct {
	agentbase.Base
	binaryMu       sync.Mutex
	resolvedBinary string
}

// New returns a ready-to-register DeepSeek Harness adapter.
func New() *Plugin {
	return &Plugin{}
}

var _ adapters.Adapter = (*Plugin)(nil)
var _ ports.Agent = (*Plugin)(nil)

// Manifest returns the adapter's static self-description.
func (p *Plugin) Manifest() adapters.Manifest {
	return adapters.Manifest{
		ID:          adapterID,
		Name:        "DeepSeek",
		Description: "Run DeepSeek Harness (dsh) worker sessions.",
		Version:     "0.0.1",
		Capabilities: []adapters.Capability{
			adapters.CapabilityAgent,
		},
	}
}

// GetConfigSpec reports the DeepSeek Harness model override. The value is the
// opaque choice the session advertises — Harness encodes each one as a JSON
// array string such as ["deepseek-official","deepseek-v4-flash"] — and AO passes
// it back unchanged when it opens a Chat session. Headless delivers the same
// selection through its process-scoped settings overlay.
func (p *Plugin) GetConfigSpec(ctx context.Context) (ports.ConfigSpec, error) {
	return agentbase.ModelEffortConfigSpec(ctx,
		"Model choice published by DeepSeek Harness, applied in Chat or headless Terminal.",
		"Literal effort choice published by the selected DeepSeek Harness model.")
}

// GetLaunchCommand opens AO's interactive DSH terminal bridge. An empty prompt
// opens its composer; it never fabricates a model request to keep a TUI alive.
func (p *Plugin) GetLaunchCommand(ctx context.Context, cfg ports.LaunchConfig) (cmd []string, err error) {
	return p.terminalCommand(ctx, cfg, "")
}

// headlessLaunchCommand retains the provider's one-shot command contract.
func (p *Plugin) headlessLaunchCommand(ctx context.Context, cfg ports.LaunchConfig) (cmd []string, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	binary, err := p.deepseekBinary(ctx)
	if err != nil {
		return nil, err
	}
	standing, err := standingInstructions(cfg.SystemPrompt, cfg.SystemPromptFile)
	if err != nil {
		return nil, err
	}
	task, err := headlessTask(cfg.Prompt, standing)
	if err != nil {
		return nil, err
	}
	settings, err := headlessSettingsArgs(ctx, cfg.DataDir, cfg.SessionID, cfg.Config)
	if err != nil {
		return nil, err
	}
	scope, err := ArtifactSettingsArgs(ctx, cfg.DataDir, cfg.SessionID, agentcli.Mailbox(cfg.Env))
	if err != nil {
		return nil, err
	}
	args := append([]string{binary, "--profile", headlessProfile}, settings...)
	args = append(args, scope...)
	return resolveWindowsShimArgv(append(args, task), exec.LookPath), nil
}

// GetRestoreCommand resumes the exact native UUID and permits an empty prompt
// for interface handoff. Unknown identities are rejected by DSH's resume API.
func (p *Plugin) GetRestoreCommand(ctx context.Context, cfg ports.RestoreConfig) (cmd []string, ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	agentSessionID := strings.TrimSpace(cfg.Session.Metadata[ports.MetadataKeyAgentSessionID])
	if agentSessionID == "" {
		return nil, false, nil
	}
	dataDir := cfg.DataDir
	if dataDir == "" {
		dataDir = cfg.Session.DataDir
	}
	cmd, err = p.terminalCommand(ctx, ports.LaunchConfig{SessionID: cfg.Session.ID, DataDir: dataDir, Config: cfg.Config, Permissions: cfg.Permissions, Prompt: cfg.Prompt, SystemPrompt: cfg.SystemPrompt, SystemPromptFile: cfg.SystemPromptFile}, agentSessionID)
	return cmd, err == nil, err
}

func (p *Plugin) headlessRestoreCommand(ctx context.Context, cfg ports.RestoreConfig) (cmd []string, ok bool, err error) {
	agentSessionID := strings.TrimSpace(cfg.Session.Metadata[ports.MetadataKeyAgentSessionID])
	if agentSessionID == "" {
		return nil, false, nil
	}

	binary, err := p.deepseekBinary(ctx)
	if err != nil {
		return nil, false, err
	}
	standing, err := standingInstructions(cfg.SystemPrompt, cfg.SystemPromptFile)
	if err != nil {
		return nil, false, err
	}
	task, err := headlessTask(cfg.Prompt, standing)
	if err != nil {
		return nil, false, err
	}
	settings, err := headlessSettingsArgs(ctx, cfg.DataDir, cfg.Session.ID, cfg.Config)
	if err != nil {
		return nil, false, err
	}
	scope, err := ArtifactSettingsArgs(ctx, cfg.DataDir, cfg.Session.ID, agentcli.Mailbox(cfg.Env))
	if err != nil {
		return nil, false, err
	}
	args := append([]string{binary, "--profile", headlessProfile}, settings...)
	args = append(args, scope...)
	return resolveWindowsShimArgv(append(args, "--session-id", agentSessionID, task), exec.LookPath), true, nil
}

// SessionInfo surfaces the native identity reported by the terminal bridge.
func (p *Plugin) SessionInfo(ctx context.Context, session ports.SessionRef) (ports.SessionInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return ports.SessionInfo{}, false, err
	}
	info, ok := agentbase.StandardSessionInfo(session)
	return info, ok, nil
}

// standingInstructions resolves AO's standing instructions: inline wins, else
// the file is read. Empty means no standing context to attach.
func standingInstructions(inline, file string) (string, error) {
	if strings.TrimSpace(inline) != "" {
		return strings.TrimSpace(inline), nil
	}
	if strings.TrimSpace(file) == "" {
		return "", nil
	}
	data, err := os.ReadFile(file) //nolint:gosec // path is AO-owned launch config
	if err != nil {
		return "", fmt.Errorf("%s: read system prompt file: %w", adapterID, err)
	}
	return strings.TrimSpace(string(data)), nil
}

// headlessTask validates the positional task argument and prepends standing
// instructions when present. DeepSeek Harness reads
// the task from stdin both when the argument is absent and when it is exactly
// "-", and a terminal launch never writes to that stdin, so both cases are
// rejected with an actionable error instead of blocking until the supervisor
// kills the session. AO's --prompt is optional, which makes the empty case the
// reachable one.
func headlessTask(prompt, standing string) (string, error) {
	switch strings.TrimSpace(prompt) {
	case "":
		return "", fmt.Errorf("%s: a terminal session needs a task; DeepSeek Harness reads stdin when the %s profile is launched without one", adapterID, headlessProfile)
	case stdioTaskLiteral:
		return "", fmt.Errorf("%s: refusing to pass %q as a task; DeepSeek Harness would read stdin instead of running it", adapterID, stdioTaskLiteral)
	}
	if strings.TrimSpace(standing) == "" {
		return prompt, nil
	}
	return "Standing instructions from Agent Orchestrator. Follow them for this whole session:\n<ao_standing_instructions>\n" +
		strings.TrimSpace(standing) + "\n</ao_standing_instructions>\n\nTask:\n" + prompt, nil
}

var deepseekBinarySpec = binaryutil.BinarySpec{
	Label:         "dsh",
	Names:         []string{"dsh"},
	WinNames:      []string{"dsh.cmd", "dsh.exe", "dsh"},
	UnixPaths:     []string{"/usr/local/bin/dsh", "/opt/homebrew/bin/dsh"},
	UnixHomePaths: binaryutil.NodeManagedUnixHomePaths("dsh"),
	NodeManaged:   true,
	WinPaths: []binaryutil.WinPath{
		{Base: binaryutil.WinAppData, Parts: []string{"npm", "dsh.cmd"}},
		{Base: binaryutil.WinAppData, Parts: []string{"npm", "dsh.exe"}},
	},
}

// ResolveDeepSeekBinary finds the `dsh` binary, searching PATH then common
// install locations. It returns a wrapped ports.ErrAgentBinaryNotFound when
// DeepSeek Harness is absent.
func ResolveDeepSeekBinary(ctx context.Context) (string, error) {
	return binaryutil.ResolveBinary(ctx, deepseekBinarySpec)
}

func (p *Plugin) deepseekBinary(ctx context.Context) (string, error) {
	p.binaryMu.Lock()
	defer p.binaryMu.Unlock()

	if p.resolvedBinary != "" {
		return p.resolvedBinary, nil
	}

	binary, err := ResolveDeepSeekBinary(ctx)
	if err != nil {
		return "", err
	}
	p.resolvedBinary = binary
	return binary, nil
}

// InvalidateBinaryResolution forgets the cached executable path, so the next
// launch resolves it again: after AO installs a managed copy, for example.
func (p *Plugin) InvalidateBinaryResolution() {
	p.binaryMu.Lock()
	p.resolvedBinary = ""
	p.binaryMu.Unlock()
}

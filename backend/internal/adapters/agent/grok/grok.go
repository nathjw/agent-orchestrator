// Package grok implements the Grok Build (xAI) agent adapter.
//
// Grok Build is xAI's terminal coding agent (binary "grok"). AO writes its own
// hook file under .grok/hooks, in the matcher-group shape Claude Code uses.
//
// Launch starts Grok's interactive TUI without a prompt. AO delivers the
// initial task through the terminal after the TUI is ready because Grok's
// `-p`/`--single` mode is headless and bare positional arguments are parsed as
// subcommands.
// AO's standing instructions are appended with `--rules` so Grok's built-in
// coding-agent system prompt is preserved. Permission handling uses
// `--permission-mode`. We also pass `--no-auto-update` for AO-managed sessions
// (parity with Codex no-update).
// Restore prefers the hook-captured native session id via `-r <id>`.
//
// SessionInfo and title/summary flow through the shared hook metadata path.
package grok

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/agentbase"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/binaryutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hooksjson"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var grokBinarySpec = binaryutil.BinarySpec{
	Label:         "grok",
	Names:         []string{"grok"},
	WinNames:      []string{"grok.cmd", "grok.exe", "grok"},
	UnixPaths:     []string{"/usr/local/bin/grok", "/opt/homebrew/bin/grok"},
	UnixHomePaths: binaryutil.NodeManagedUnixHomePaths("grok", []string{".grok", "bin", "grok"}),
	NodeManaged:   true,
	WinPaths: []binaryutil.WinPath{
		{Base: binaryutil.WinAppData, Parts: []string{"npm", "grok.cmd"}},
		{Base: binaryutil.WinAppData, Parts: []string{"npm", "grok.exe"}},
		{Base: binaryutil.WinHome, Parts: []string{".grok", "bin", "grok.exe"}},
	},
}

const (
	grokHooksFileName     = "ao.json"
	grokHookCommandPrefix = "ao hooks grok "
	grokHookTimeout       = 30
)

// grokManagedHooks carry no matcher so each fires for every sub-type: Grok
// reports a fresh session as "new" and a resumed one as "load". Permission
// prompts arrive as a Notification; Grok has no PermissionRequest event.
var grokManagedHooks = []hooksjson.HookSpec{
	{Event: "SessionStart", Command: grokHookCommandPrefix + "session-start"},
	{Event: "UserPromptSubmit", Command: grokHookCommandPrefix + "user-prompt-submit"},
	{Event: "PreToolUse", Command: grokHookCommandPrefix + "pre-tool-use"},
	{Event: "PostToolUse", Command: grokHookCommandPrefix + "post-tool-use"},
	{Event: "PostToolUseFailure", Command: grokHookCommandPrefix + "post-tool-use-failure"},
	{Event: "Notification", Command: grokHookCommandPrefix + "notification"},
	{Event: "Stop", Command: grokHookCommandPrefix + "stop"},
	// Each of these replaces Stop when a turn ends with an API error or is
	// cancelled, so without them the session would stay active.
	{Event: "StopFailure", Command: grokHookCommandPrefix + "stop-failure"},
	{Event: "StopCancelled", Command: grokHookCommandPrefix + "interrupt"},
	{Event: "SessionEnd", Command: grokHookCommandPrefix + "session-end"},
}

var grokHooks = hooksjson.Manager{
	Label:         "grok",
	CommandPrefix: grokHookCommandPrefix,
	Timeout:       grokHookTimeout,
	Path:          grokHooksPath,
	Managed:       grokManagedHooks,
}

// Plugin is the Grok Build agent adapter.
type Plugin struct {
	agentbase.Base
	binaryMu       sync.Mutex
	resolvedBinary string
}

// New returns a ready-to-register Grok adapter.
func New() *Plugin {
	return &Plugin{}
}

// EmitsSemanticMessageAcceptance reports that Grok's
// UserPromptSubmit hook includes the accepted prompt text.
func (p *Plugin) EmitsSemanticMessageAcceptance() bool { return true }

var _ adapters.Adapter = (*Plugin)(nil)
var _ ports.Agent = (*Plugin)(nil)
var _ ports.SemanticMessageAcceptanceSignaler = (*Plugin)(nil)

// Manifest returns the adapter's static self-description.
func (p *Plugin) Manifest() adapters.Manifest {
	return adapters.Manifest{
		ID:          "grok",
		Name:        "Grok Build",
		Description: "Run xAI Grok Build worker sessions.",
		Version:     "0.0.1",
		Capabilities: []adapters.Capability{
			adapters.CapabilityAgent,
		},
	}
}

// GetConfigSpec reports Grok Build's optional model and effort overrides.
func (p *Plugin) GetConfigSpec(ctx context.Context) (ports.ConfigSpec, error) {
	return agentbase.ModelEffortConfigSpec(ctx, "Model override passed to `grok --model`.", "Reasoning effort passed to `grok --effort`.")
}

// GetLaunchCommand builds `grok --no-auto-update [--permission-mode <mode>]`
// and leaves the prompt for AO's after-start terminal delivery. Grok's
// `-p`/`--single` flag runs one headless turn and exits, while a bare prompt is
// parsed as a subcommand by current Grok versions.
//
// Uses --permission-mode (acceptEdits / auto / bypassPermissions) to match
// `grok -h` output. Default omits the flag so Grok uses its config.
func (p *Plugin) GetLaunchCommand(ctx context.Context, cfg ports.LaunchConfig) (cmd []string, err error) {
	binary, err := p.grokBinary(ctx)
	if err != nil {
		return nil, err
	}

	cmd = []string{binary, "--no-auto-update"}
	appendApprovalFlags(&cmd, cfg.Permissions)
	agentbase.AppendModelFlag(&cmd, cfg.Config, "--model")
	agentbase.AppendEffortFlag(&cmd, cfg.Config, "--effort")

	return withRules(cmd, cfg.SystemPrompt, cfg.SystemPromptFile)
}

// GetPromptDeliveryStrategy reports that AO should inject prompted Grok tasks
// into the interactive terminal after startup.
func (p *Plugin) GetPromptDeliveryStrategy(ctx context.Context, _ ports.LaunchConfig) (ports.PromptDeliveryStrategy, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return ports.PromptDeliveryAfterStart, nil
}

// grokTrustDialogMarker is the heading of Grok's folder-trust dialog, where
// "n" means "No, quit".
const grokTrustDialogMarker = "Do you trust the contents of this directory?"

// PromptReadinessHints waits for Grok's interactive UI before AO injects the
// worker's first task. Grok draws on the alternate screen, so the composer's
// shortcut footer is only visible in the rendered viewport. Timeout falls back to
// delivery so a changed startup banner cannot permanently block spawning, but
// never while the trust dialog is still waiting for an answer.
func (p *Plugin) PromptReadinessHints(ctx context.Context, _ ports.LaunchConfig) (ports.PromptReadinessHints, error) {
	if err := ctx.Err(); err != nil {
		return ports.PromptReadinessHints{}, err
	}
	return ports.PromptReadinessHints{
		InitialDelay:     750 * time.Millisecond,
		Patterns:         []string{"Ctrl+x:shortcuts"},
		PollInterval:     200 * time.Millisecond,
		Timeout:          8 * time.Second,
		Lines:            80,
		RenderedScreen:   true,
		BlockingPatterns: []string{grokTrustDialogMarker},
	}, nil
}

// GetAgentHooks writes AO's hooks to .grok/hooks/ao.json. Project hooks run only
// in a trusted folder, which PreLaunch records.
func (p *Plugin) GetAgentHooks(ctx context.Context, cfg ports.WorkspaceHookConfig) error {
	return grokHooks.Install(ctx, cfg.WorkspacePath)
}

// UninstallHooks removes AO's hooks from the workspace.
func (p *Plugin) UninstallHooks(ctx context.Context, workspacePath string) error {
	return grokHooks.Uninstall(ctx, workspacePath)
}

// AreHooksInstalled reports whether AO's hooks are present in the workspace.
func (p *Plugin) AreHooksInstalled(ctx context.Context, workspacePath string) (bool, error) {
	return grokHooks.AreInstalled(ctx, workspacePath)
}

// GetRestoreCommand resumes a prior grok session by its captured id, building
// `grok --no-auto-update [--permission-mode <mode>] -r <agentSessionId>`
// when we have a hook-captured native id. ok=false otherwise, so the restore
// manager falls back to a fresh launch with AO's saved system prompt.
func (p *Plugin) GetRestoreCommand(ctx context.Context, cfg ports.RestoreConfig) (cmd []string, ok bool, err error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	agentSessionID := strings.TrimSpace(cfg.Session.Metadata[ports.MetadataKeyAgentSessionID])
	if agentSessionID == "" {
		return nil, false, nil
	}

	binary, err := p.grokBinary(ctx)
	if err != nil {
		return nil, false, err
	}

	cmd = make([]string, 0, 4)
	cmd = append(cmd, binary, "--no-auto-update")
	appendApprovalFlags(&cmd, cfg.Permissions)
	agentbase.AppendModelFlag(&cmd, cfg.Config, "--model")
	agentbase.AppendEffortFlag(&cmd, cfg.Config, "--effort")
	cmd, err = withRules(append(cmd, "-r", agentSessionID), cfg.SystemPrompt, cfg.SystemPromptFile)
	return cmd, err == nil, err
}

// SessionInfo reads hook-derived metadata under AO's normalized keys ("title",
// "summary", "agentSessionId").
func (p *Plugin) SessionInfo(ctx context.Context, session ports.SessionRef) (ports.SessionInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return ports.SessionInfo{}, false, err
	}
	info, ok := agentbase.StandardSessionInfo(session)
	return info, ok, nil
}

// ResolveGrokBinary finds the `grok` binary (xAI Grok Build CLI).
func ResolveGrokBinary(ctx context.Context) (string, error) {
	return binaryutil.ResolveBinary(ctx, grokBinarySpec)
}

func (p *Plugin) grokBinary(ctx context.Context) (string, error) {
	p.binaryMu.Lock()
	defer p.binaryMu.Unlock()

	if p.resolvedBinary != "" {
		return p.resolvedBinary, nil
	}

	binary, err := ResolveGrokBinary(ctx)
	if err != nil {
		return "", err
	}
	p.resolvedBinary = binary
	return binary, nil
}

func grokHooksPath(workspacePath string) string {
	return filepath.Join(workspacePath, ".grok", "hooks", grokHooksFileName)
}

func appendApprovalFlags(cmd *[]string, permissions ports.PermissionMode) {
	switch ports.NormalizePermissionMode(permissions) {
	case ports.PermissionModeDefault:
		// No flag: defer to the user's ~/.grok/config.toml (or default behavior).
	case ports.PermissionModeAcceptEdits:
		*cmd = append(*cmd, "--permission-mode", "acceptEdits")
	case ports.PermissionModeAuto:
		*cmd = append(*cmd, "--permission-mode", "auto")
	case ports.PermissionModeBypassPermissions:
		*cmd = append(*cmd, "--permission-mode", "bypassPermissions")
	}
}

// maxRulesBytes is the Linux limit on one argument, including its NUL.
const maxRulesBytes = 128 * 1024

// rulesFromFile appends the prompt file's text as --rules, which accepts
// inline text only, then becomes Grok. tmux refuses launch commands over
// 16 KiB, and AO's standing instructions are often longer.
const rulesFromFile = `rules=$(cat "$1") || exit 1; shift; exec "$@" --rules "$rules"`

// withRules adds AO's standing instructions to a Grok command, reading them
// from AO's prompt file at launch where a POSIX shell is available.
func withRules(cmd []string, inline, file string) ([]string, error) {
	if file != "" {
		info, err := os.Stat(file)
		if err == nil && info.Size() >= maxRulesBytes {
			return nil, rulesTooLong(info.Size())
		}
		if err == nil && runtime.GOOS != "windows" {
			return append([]string{"/bin/sh", "-c", rulesFromFile, "grok", file}, cmd...), nil
		}
		if inline == "" {
			data, err := os.ReadFile(file) //nolint:gosec // path is AO-owned launch config
			if err != nil {
				return nil, fmt.Errorf("grok: read system prompt file: %w", err)
			}
			inline = strings.TrimRight(string(data), "\n")
		}
	}
	if inline == "" {
		return cmd, nil
	}
	if len(inline) >= maxRulesBytes {
		return nil, rulesTooLong(int64(len(inline)))
	}
	return append(cmd, "--rules", inline), nil
}

func rulesTooLong(size int64) error {
	return fmt.Errorf("grok: standing instructions exceed the 128 KiB launch limit (%d bytes); shorten MEMORY.md or standing instructions", size)
}

// ValidatePromptTransport checks that the standing prompt fits a terminal
// launch. Chat sends it over ACP, which has no such limit.
func (p *Plugin) ValidatePromptTransport(ctx context.Context, cfg ports.LaunchConfig, mode domain.SessionMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if mode != domain.SessionModeChat && len(cfg.SystemPrompt) >= maxRulesBytes {
		return rulesTooLong(int64(len(cfg.SystemPrompt)))
	}
	return nil
}

var _ ports.AgentPromptTransportValidator = (*Plugin)(nil)

// InvalidateBinaryResolution forgets the cached executable path, so the next
// launch resolves it again: after AO installs a managed copy, for example.
func (p *Plugin) InvalidateBinaryResolution() {
	p.binaryMu.Lock()
	p.resolvedBinary = ""
	p.binaryMu.Unlock()
}

// SupportsExactTerminalResume declares exact-conversation terminal restore.
// The restore command re-applies session options and explicitly selects the
// captured native conversation rather than selecting the latest session.
func (*Plugin) SupportsExactTerminalResume() bool { return true }

var _ ports.AgentExactTerminalResumer = (*Plugin)(nil)

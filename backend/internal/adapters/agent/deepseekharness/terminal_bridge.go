package deepseekharness

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

//go:embed terminal_bridge.mjs
var terminalBridgeScript []byte

// EmitsSemanticMessageAcceptance reports admission by the managed ACP bridge.
func (p *Plugin) EmitsSemanticMessageAcceptance() bool { return true }

// EmitsCoordinationTurns reports durable, prompt-correlated native boundaries.
func (p *Plugin) EmitsCoordinationTurns() bool { return true }

// EncodeTerminalMessage preserves multiline prompts, including embedded AO tags,
// as one line for readline. The bridge decodes before admission or model input.
func (p *Plugin) EncodeTerminalMessage(message string) string {
	return "AO_INPUT_V1:" + base64.StdEncoding.EncodeToString([]byte(message))
}

func (p *Plugin) terminalCommand(ctx context.Context, cfg ports.LaunchConfig, nativeID string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(cfg.DataDir) {
		return nil, fmt.Errorf("deepseek-harness: AO data directory required for terminal bridge")
	}
	binary, err := p.deepseekBinary(ctx)
	if err != nil {
		return nil, err
	}
	node := resolveNodeRuntime(filepath.Dir(binary), exec.LookPath)
	if node == "" {
		return nil, fmt.Errorf("deepseek-harness: Node runtime required for terminal bridge")
	}
	standing, err := standingInstructions(cfg.SystemPrompt, cfg.SystemPromptFile)
	if err != nil {
		return nil, err
	}
	ao, err := os.Executable()
	if err != nil {
		return nil, err
	}
	scope, err := PolicySettingsArgs(ctx, cfg.DataDir, cfg.SessionID, "terminal", WorkerSandboxMode(cfg.Permissions), true, agentcli.Mailbox(cfg.Env))
	if err != nil {
		return nil, err
	}
	instructions, err := InstructionsSettingsArgs(ctx, cfg.DataDir, cfg.SessionID, "terminal", standing)
	if err != nil {
		return nil, err
	}
	scope = append(scope, instructions...)
	config := map[string]any{"argv": resolveWindowsShimArgv(append([]string{binary, "--profile", "acp"}, scope...), exec.LookPath), "ao": ao, "nativeID": nativeID, "model": cfg.Config.Model, "effort": cfg.Config.Effort, "permissions": ports.NormalizePermissionMode(cfg.Permissions), "autoApproveKinds": AutoApprovalKinds(cfg.Permissions), "prompt": cfg.Prompt}
	data, err := json.Marshal(config)
	if err != nil {
		return nil, err
	}
	root := filepath.Join(cfg.DataDir, "agent-runtime", "deepseek-harness")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	script := filepath.Join(root, "terminal-bridge.mjs")
	if err := hookutil.AtomicWriteFile(script, terminalBridgeScript, 0o600); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append([]byte(cfg.SessionID+"\x00"), data...))
	path := filepath.Join(root, fmt.Sprintf("terminal-%x.json", sum[:16]))
	if err := hookutil.AtomicWriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	return []string{node, script, path}, nil
}

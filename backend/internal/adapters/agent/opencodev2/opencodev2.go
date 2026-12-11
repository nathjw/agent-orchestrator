// Package opencodev2 implements the official OpenCode 2 TUI contract. The
// executable name is still opencode; the registry identity is opencode-v2.
package opencodev2

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/agentbase"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/opencode"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/opencodeidentity"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentlaunch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

// Plugin is the OpenCode 2 TUI agent adapter.
type Plugin struct {
	agentbase.Base
	// nativeBinary is set only by adapter tests.
	nativeBinary string
}

// New returns an OpenCode 2 adapter.
func New() *Plugin { return &Plugin{} }

var _ adapters.Adapter = (*Plugin)(nil)
var _ ports.Agent = (*Plugin)(nil)
var _ ports.AgentAuthChecker = (*Plugin)(nil)
var _ ports.AgentBinaryResolver = (*Plugin)(nil)
var _ ports.SemanticMessageAcceptanceSignaler = (*Plugin)(nil)

// Manifest describes the adapter.
func (p *Plugin) Manifest() adapters.Manifest {
	return adapters.Manifest{ID: string(domain.HarnessOpenCodeV2), Name: "OpenCode 2", Description: "Run OpenCode 2 worker sessions.", Version: "0.0.1", Capabilities: []adapters.Capability{adapters.CapabilityAgent}}
}

// EmitsSemanticMessageAcceptance uses inbox.delivered, after native admission.
// The earlier inbox.enqueued observation never confirms provider acceptance.
func (p *Plugin) EmitsSemanticMessageAcceptance() bool { return true }

// EmitsCoordinationTurns reports spooled admissions and execution outcomes from
// the managed plugin, with a per-launch acknowledgement for older processes.
func (p *Plugin) EmitsCoordinationTurns() bool { return true }

// ResolveBinary resolves the shared opencode executable and requires the v2
// command contract before catalog, authentication, install verification, or a
// session can use it.
func (p *Plugin) ResolveBinary(ctx context.Context) (string, error) {
	return opencode.ResolveBinaryForMajor(ctx, 2)
}

// GetConfigSpec returns the model and native variant overrides.
func (p *Plugin) GetConfigSpec(ctx context.Context) (ports.ConfigSpec, error) {
	return agentbase.ModelEffortConfigSpec(ctx, "Model override for the OpenCode 2 session agent.", "Reasoning variant published by the selected OpenCode 2 model.")
}

// GetLaunchCommand builds the OpenCode 2 launch argv.
func (p *Plugin) GetLaunchCommand(ctx context.Context, cfg ports.LaunchConfig) ([]string, error) {
	binary, err := opencode.ResolveBinaryForMajor(ctx, 2)
	if err != nil {
		return nil, err
	}
	return command(ctx, binary, cfg, "")
}

// GetRestoreCommand builds the OpenCode 2 restore argv.
func (p *Plugin) GetRestoreCommand(ctx context.Context, cfg ports.RestoreConfig) ([]string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	nativeID := strings.TrimSpace(cfg.Session.Metadata[ports.MetadataKeyAgentSessionID])
	if nativeID == "" {
		return nil, false, nil
	}
	if strings.HasPrefix(nativeID, "ao-harness:") {
		var err error
		nativeID, err = opencodeidentity.Decode(domain.HarnessOpenCodeV2, nativeID)
		if err != nil {
			return nil, false, err
		}
	}
	binary, err := opencode.ResolveBinaryForMajor(ctx, 2)
	if err != nil {
		return nil, false, err
	}
	dataDir := cfg.DataDir
	if dataDir == "" {
		dataDir = cfg.Session.DataDir
	}
	cmd, err := command(ctx, binary, ports.LaunchConfig{Config: cfg.Config, SessionID: cfg.Session.ID, DataDir: dataDir, Permissions: cfg.Permissions, Prompt: cfg.Prompt, SystemPrompt: cfg.SystemPrompt, SystemPromptFile: cfg.SystemPromptFile, Env: cfg.Env}, nativeID)
	return cmd, err == nil, err
}

// The v2 root TUI has no --model/--agent flags. Select the AO agent through
// default_agent in the highest-precedence inline config. --prompt=<value>
// keeps even leading-dash prompts a single string value in the Effect CLI.
func command(ctx context.Context, binary string, cfg ports.LaunchConfig, nativeID string) ([]string, error) {
	if cfg.DataDir != "" && !filepath.IsAbs(cfg.DataDir) {
		return nil, fmt.Errorf("opencode-v2: AO data directory must be absolute")
	}
	prompt := cfg.SystemPrompt
	if prompt == "" && cfg.SystemPromptFile != "" {
		data, err := os.ReadFile(cfg.SystemPromptFile)
		if err != nil {
			return nil, fmt.Errorf("opencode-v2: read system prompt: %w", err)
		}
		prompt = string(data)
	}
	model := strings.TrimSpace(cfg.Config.Model)
	if effort := strings.TrimSpace(cfg.Config.Effort); effort != "" {
		if model == "" {
			return nil, fmt.Errorf("opencode-v2: an effort override requires a selected model")
		}
		// Native v2 model references select variants with #variant. ACP Chat
		// instead sets its model and effort config options separately.
		model, _, _ = strings.Cut(model, "#")
		model += "#" + effort
	}
	content, err := prepareConfigContent(configContentEnv(cfg.Env), cfg.SessionID, prompt, model, cfg.Permissions)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dataHome, err := DataHome(ctx)
	if err != nil {
		return nil, fmt.Errorf("opencode-v2: prepare data home: %w", err)
	}
	var envArgs []string
	envArgs = append(envArgs, "XDG_DATA_HOME="+dataHome)
	if content != "" {
		envArgs = append(envArgs, "OPENCODE_CONFIG_CONTENT="+content)
	}
	var cmd []string
	if len(envArgs) > 0 {
		cmd = append([]string{"env"}, envArgs...)
	}
	cmd = append(cmd, binary, "--standalone")
	switch ports.NormalizePermissionMode(cfg.Permissions) {
	case ports.PermissionModeAuto:
		cmd = append(cmd, "--auto")
	case ports.PermissionModeBypassPermissions:
		cmd = append(cmd, "--dangerously-skip-permissions")
	}
	if nativeID != "" {
		cmd = append(cmd, "--session", nativeID)
	}
	if cfg.Prompt != "" {
		cmd = append(cmd, "--prompt="+cfg.Prompt)
	}
	return withTerminalState(cmd, cfg), nil
}

type permissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// Only AO's selected agent and default_agent are owned here. User config files,
// credentials, other agents, provider settings, and top-level permission rules
// remain intact. Native v2 applies inline config after project config and
// appends agent rules after global rules (last matching permission wins).
func prepareConfigContent(existing, sessionID, prompt, model string, mode ports.PermissionMode) (string, error) {
	model = strings.TrimSpace(model)
	mode = ports.NormalizePermissionMode(mode)
	if prompt == "" && model == "" && mode != ports.PermissionModeAcceptEdits && mode != ports.PermissionModeBypassPermissions {
		return "", nil
	}
	config := map[string]json.RawMessage{}
	if strings.TrimSpace(existing) != "" {
		if err := json.Unmarshal([]byte(existing), &config); err != nil || config == nil {
			return "", fmt.Errorf("opencode-v2: OPENCODE_CONFIG_CONTENT must be a JSON object")
		}
	}
	agents := map[string]json.RawMessage{}
	if raw, ok := config["agents"]; ok {
		if err := json.Unmarshal(raw, &agents); err != nil || agents == nil {
			return "", fmt.Errorf("opencode-v2: OPENCODE_CONFIG_CONTENT agents must be an object")
		}
	}
	name := aoAgentName(sessionID)
	agent := map[string]any{}
	if raw, ok := agents[name]; ok {
		if err := json.Unmarshal(raw, &agent); err != nil || agent == nil {
			return "", fmt.Errorf("opencode-v2: OPENCODE_CONFIG_CONTENT agent %q must be an object", name)
		}
	}
	// agents.build.permissions is left untouched: inline config replaces arrays on
	// merge, so writing it would clear file-defined build-agent rules.
	agent["mode"] = "primary"
	if prompt != "" {
		agent["system"] = prompt
	}
	delete(agent, "model")
	if model != "" {
		agent["model"] = model
	}
	delete(agent, "permissions")
	switch mode {
	case ports.PermissionModeAcceptEdits:
		agent["permissions"] = []permissionRule{{Action: "edit", Resource: "*", Effect: "allow"}}
	case ports.PermissionModeBypassPermissions:
		agent["permissions"] = []permissionRule{{Action: "*", Resource: "*", Effect: "allow"}}
	}
	raw, err := json.Marshal(agent)
	if err != nil {
		return "", err
	}
	agents[name] = raw
	config["agents"], err = json.Marshal(agents)
	if err != nil {
		return "", err
	}
	config["default_agent"], err = json.Marshal(name)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return "", err
	}
	if err := agentlaunch.ValidateConfigEnv("OPENCODE_CONFIG_CONTENT", string(data)); err != nil {
		return "", err
	}
	return string(data), nil
}

// PrepareACPConfigContent merges AO's standing instructions and permission
// boundary into OpenCode 2's built-in build agent. OpenCode's ACP bridge may
// snapshot its built-in modes before custom agents finish loading, so AO keeps
// the provider-visible mode stable and answers its permission requests itself.
// User-owned providers, top-level permission rules, and unrelated agents remain
// untouched.
func PrepareACPConfigContent(existing, systemPrompt string, _ ports.PermissionMode) (string, error) {
	config := map[string]json.RawMessage{}
	if strings.TrimSpace(existing) != "" {
		if err := json.Unmarshal([]byte(existing), &config); err != nil || config == nil {
			return "", fmt.Errorf("opencode-v2: OPENCODE_CONFIG_CONTENT must be a JSON object")
		}
	}
	agents := map[string]json.RawMessage{}
	if raw, ok := config["agents"]; ok {
		if err := json.Unmarshal(raw, &agents); err != nil || agents == nil {
			return "", fmt.Errorf("opencode-v2: OPENCODE_CONFIG_CONTENT agents must be an object")
		}
	}
	const name = "build"
	agent := map[string]any{}
	if raw, ok := agents[name]; ok {
		if err := json.Unmarshal(raw, &agent); err != nil || agent == nil {
			return "", fmt.Errorf("opencode-v2: OPENCODE_CONFIG_CONTENT agent %q must be an object", name)
		}
	}
	// agents.build.permissions is left untouched: inline config replaces arrays on
	// merge, so writing it would clear file-defined build-agent rules.
	agent["mode"] = "primary"
	if systemPrompt != "" {
		agent["system"] = systemPrompt + "\n\n" + acpQuestionGuidance
	}
	raw, err := json.Marshal(agent)
	if err != nil {
		return "", err
	}
	agents[name] = raw
	config["agents"], err = json.Marshal(agents)
	if err != nil {
		return "", err
	}
	config["default_agent"], err = json.Marshal(name)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(config)
	if err != nil {
		return "", fmt.Errorf("opencode-v2: encode ACP agent config: %w", err)
	}
	if err := agentlaunch.ValidateConfigEnv("OPENCODE_CONFIG_CONTENT", string(data)); err != nil {
		return "", err
	}
	return string(data), nil
}

const acpQuestionGuidance = "Use the question tool for user choices. If OpenCode says a question couldn't be shown, retry once with neutral question/choice wording: its ACP filter blocks password/secret/token/API-key/credential words. Never request credential values. If retrying fails, ask in your reply."

func aoAgentName(sessionID string) string {
	name := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, strings.TrimSpace(sessionID))
	name = strings.Trim(name, "-_")
	if name == "" {
		return "ao-system-prompt"
	}
	return "ao-" + name
}

// SessionInfo returns the standard session info.
func (p *Plugin) SessionInfo(ctx context.Context, session ports.SessionRef) (ports.SessionInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return ports.SessionInfo{}, false, err
	}
	info, ok := agentbase.StandardSessionInfo(session)
	return info, ok, nil
}

// AuthStatus reports authenticated integrations, including environment connections.
// Keep this probe private so readiness never starts/replaces a shared service.
func (p *Plugin) AuthStatus(ctx context.Context) (ports.AgentAuthStatus, error) {
	binary, err := opencode.ResolveBinaryForMajor(ctx, 2)
	if err != nil {
		return ports.AgentAuthStatusUnknown, err
	}
	dataHome, err := DataHome(ctx)
	if err != nil {
		return ports.AgentAuthStatusUnknown, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := aoprocess.CommandContext(probeCtx, binary, "auth", "list", "--standalone", "--format", "json")
	cmd.Env = append(os.Environ(), "XDG_DATA_HOME="+dataHome)
	cmd.WaitDelay = 100 * time.Millisecond
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return ports.AgentAuthStatusUnknown, ctx.Err()
	}
	if err != nil {
		return ports.AgentAuthStatusUnknown, nil
	}
	var integrations []struct {
		Connections []json.RawMessage `json:"connections"`
	}
	if err := json.Unmarshal(out, &integrations); err != nil {
		return ports.AgentAuthStatusUnknown, nil
	}
	for _, integration := range integrations {
		if len(integration.Connections) > 0 {
			ports.RecordAuthEvidence(ctx, domain.CommandSource(binary, "auth", "list"))
			return ports.AgentAuthStatusAuthorized, nil
		}
	}
	return ports.AgentAuthStatusUnknown, nil
}

// Package opencodev2acp binds the user's OpenCode 2 installation to AO's
// reusable ACP Chat transport.
package opencodev2acp

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/opencodev2"
	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/nativeacp"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/opencodeidentity"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/reviewer/opencodev2policy"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentlaunch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// New launches `opencode acp` from the exact major-two binary resolved by the
// OpenCode 2 agent plugin. The shared ACP driver owns the detached host and
// transport lifecycle.
func New(plugin nativeacp.Plugin, log *slog.Logger) ports.ChatDriver {
	return &workspaceDriver{Driver: nativeacp.New(plugin, nativeacp.Config{
		Harness:              domain.HarnessOpenCodeV2,
		Configure:            configure,
		SessionMode:          sessionMode,
		SessionOptions:       sessionOptions,
		PermissionPolicy:     permissionPolicy,
		ReadOnly:             readOnlySession,
		ValidateTurnSettings: validateTurnSettings,
		EncodeProviderConversationID: func(providerID string) string {
			return opencodeidentity.Encode(domain.HarnessOpenCodeV2, providerID)
		},
		DecodeProviderConversationID: func(providerID string) (string, error) {
			return opencodeidentity.Decode(domain.HarnessOpenCodeV2, providerID)
		},
	}, log), plugin: plugin}
}

// Embed the concrete transport so its optional reconnection, discovery and
// environment contracts remain available alongside the workspace copier.
type workspaceDriver struct {
	*acpdriver.Driver
	plugin nativeacp.Plugin
}

func (d *workspaceDriver) ForkIntoWorkspace(ctx context.Context, sourceID, sourceWorkspace, cut string, cfg ports.ChatStartConfig) (string, error) {
	forker, ok := d.plugin.(ports.AgentNativeSessionForker)
	if !ok {
		return "", ports.ErrChatCapabilityUnavailable
	}
	raw, err := opencodeidentity.Decode(domain.HarnessOpenCodeV2, sourceID)
	if err != nil {
		return "", err
	}
	id, err := forker.ForkNativeSession(ctx, raw, sourceWorkspace, cut, ports.ForkTarget{
		SessionID: cfg.SessionID, DataDir: cfg.DataDir, WorkspacePath: cfg.WorkspacePath, Env: cfg.Env,
	})
	if err != nil {
		return "", err
	}
	return opencodeidentity.Encode(domain.HarnessOpenCodeV2, id), nil
}

func configure(ctx context.Context, cfg acpdriver.LaunchConfig) ([]string, map[string]string, error) {
	content, err := opencodev2.PrepareACPConfigContent(
		cfg.Env["OPENCODE_CONFIG_CONTENT"], cfg.SystemPrompt, cfg.Permissions)
	if err != nil {
		return nil, nil, err
	}
	if cfg.ReadOnly || cfg.Env["AO_REVIEW_SESSION_ID"] != "" {
		mode := cfg.Permissions
		if cfg.ReadOnly {
			mode = ports.PermissionModeDefault
		}
		content, err = opencodev2policy.PrepareConfigContent(content, cfg.Env["AO_REVIEW_TASK_PROMPT_ROOT"], mode)
		if err != nil {
			return nil, nil, err
		}
	}
	if err := agentlaunch.ValidateConfigEnv("OPENCODE_CONFIG_CONTENT", content); err != nil {
		return nil, nil, err
	}
	dataHome, err := opencodev2.DataHome(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("opencode-v2 ACP: prepare data home: %w", err)
	}
	env := map[string]string{"OPENCODE_CONFIG_CONTENT": content, "XDG_DATA_HOME": dataHome}
	return []string{"acp"}, env, nil
}

// OpenCode 2's ACP bridge advertises the built-in modes before custom agents
// have necessarily loaded. Keep the provider mode stable and implement AO's
// approval postures through permissionPolicy.
func sessionMode(ports.PermissionMode) string {
	return "build"
}

// Inline agent rules admit inspection and reporting without asking. Any
// unexpected request is refused rather than parked indefinitely for a person.
func readOnlySession(acpdriver.LaunchConfig) acpdriver.ReadOnlySession {
	return acpdriver.ReadOnlySession{Mode: "build", PermissionPolicy: func(_ ports.PermissionMode, params acpsdk.RequestPermissionRequest) (acpsdk.PermissionOptionId, bool) {
		for _, option := range params.Options {
			if option.Kind == acpsdk.PermissionOptionKindRejectOnce || option.Kind == acpsdk.PermissionOptionKindRejectAlways {
				return option.OptionId, true
			}
		}
		return acpdriver.CancelPermission, true
	}}
}

func sessionOptions(settings ports.ChatTurnSettings) []acpdriver.SessionOption {
	options := make([]acpdriver.SessionOption, 0, 2)
	if settings.Model != "" {
		options = append(options, acpdriver.SessionOption{ID: "model", Value: settings.Model})
	}
	// Selecting a model may reset its variant, so effort is deliberately applied
	// after the provider's model option.
	if settings.Effort != "" {
		options = append(options, acpdriver.SessionOption{ID: "effort", Value: settings.Effort})
	}
	if len(options) == 0 {
		return nil
	}
	return options
}

func validateTurnSettings(_ ports.PermissionMode, settings ports.ChatTurnSettings) error {
	if settings.Model == "" {
		return nil
	}
	provider, model, found := strings.Cut(settings.Model, "/")
	if !found || provider == "" || model == "" ||
		strings.TrimSpace(provider) != provider || strings.TrimSpace(model) != model {
		return fmt.Errorf("%w: OpenCode 2 model %q must use provider/model format (for example, anthropic/claude-sonnet); select a full model ID from `opencode models`, or clear the model override to use agent settings", ports.ErrChatConfigOptionInvalid, settings.Model)
	}
	return nil
}

// Default leaves the request for a person. Accept-edits answers only edit-like
// requests, while auto answers every request that offers an allow-once choice.
// Bypass is enforced by the selected v2 agent, so it raises no request here.
func permissionPolicy(
	mode ports.PermissionMode,
	params acpsdk.RequestPermissionRequest,
) (acpsdk.PermissionOptionId, bool) {
	mode = ports.NormalizePermissionMode(mode)
	kind := params.ToolCall.Kind
	if mode != ports.PermissionModeAuto && mode != ports.PermissionModeBypassPermissions &&
		(mode != ports.PermissionModeAcceptEdits || kind == nil ||
			(*kind != acpsdk.ToolKindEdit && *kind != acpsdk.ToolKindDelete && *kind != acpsdk.ToolKindMove)) {
		return "", false
	}
	for _, option := range params.Options {
		if option.Kind == acpsdk.PermissionOptionKindAllowOnce {
			return option.OptionId, true
		}
	}
	return "", false
}

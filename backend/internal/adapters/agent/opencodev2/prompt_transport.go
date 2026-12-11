package opencodev2

import (
	"context"
	"os"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// ValidatePromptTransport checks the encoded configuration without writing runtime state.
func (p *Plugin) ValidatePromptTransport(ctx context.Context, cfg ports.LaunchConfig, mode domain.SessionMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	existing := configContentEnv(cfg.Env)
	if mode == domain.SessionModeChat {
		_, err := PrepareACPConfigContent(existing, cfg.SystemPrompt, cfg.Permissions)
		return err
	}
	model := strings.TrimSpace(cfg.Config.Model)
	if effort := strings.TrimSpace(cfg.Config.Effort); effort != "" {
		model, _, _ = strings.Cut(model, "#")
		model += "#" + effort
	}
	_, err := prepareConfigContent(existing, cfg.SessionID, cfg.SystemPrompt, model, cfg.Permissions)
	return err
}

func configContentEnv(env map[string]string) string {
	if content, ok := env["OPENCODE_CONFIG_CONTENT"]; ok {
		return content
	}
	return os.Getenv("OPENCODE_CONFIG_CONTENT")
}

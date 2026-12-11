package sessionmanager

import (
	"context"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (m *Manager) sessionMemoryPrompt(ctx context.Context, config domain.ProjectConfig, id domain.SessionID, policy *promptTaskPolicy) (string, error) {
	if policy == nil {
		if m.store == nil {
			return "", nil
		}
		rec, ok, err := m.store.GetSession(ctx, id)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", nil
		}
		policy = &promptTaskPolicy{UseMemories: rec.UseMemories, Harness: rec.Harness}
	}
	if !policy.UseMemories || policy.Harness == domain.HarnessClaudeCode {
		return "", nil
	}
	directory, err := m.memoryDirectory(ctx, config)
	if err != nil {
		return "", err
	}
	if directory == "" {
		return "", apierr.Invalid("MEMORY_DIRECTORY_REQUIRED", "Configure a memory directory for this host or project before using memories", nil)
	}
	prompt, err := memory.Prompt(ctx, directory)
	if err != nil {
		return "", apierr.Invalid("MEMORY_INDEX_INVALID", err.Error(), nil)
	}
	return prompt, nil
}

// Validate the complete standing prompt with the adapter's real JSON encoder
// before creating or promoting a task. Reserve 4 KiB of source text for the
// durable session identity, artifact paths and queue policy added after creation;
// the encoder also accounts for escaping and repeated agent definitions.
func (m *Manager) preflightMemoryTransport(ctx context.Context, cfg ports.SpawnConfig, project domain.ProjectConfig, config ports.AgentConfig) error {
	if !cfg.UseMemories {
		return nil
	}
	agent, _ := m.agents.Agent(cfg.Harness)
	validator, ok := agent.(ports.AgentPromptTransportValidator)
	if !ok {
		return nil
	}
	_, prompt, err := m.buildSpawnTexts(ctx, cfg, domain.SessionID(strings.Repeat("x", 256)))
	if err != nil {
		return err
	}
	prompt += strings.Repeat(" ", 4*1024)
	env := m.chatPreflightEnv(cfg, project.Env)
	err = validator.ValidatePromptTransport(ctx, ports.LaunchConfig{DataDir: m.dataDir, SessionID: strings.Repeat("x", 256), SystemPrompt: prompt, Config: config, Permissions: config.Permissions, Env: env}, cfg.RequestedMode)
	if err != nil {
		return apierr.Invalid("MEMORY_PROMPT_TRANSPORT", err.Error(), nil)
	}
	return nil
}

func (m *Manager) memoryDirectory(ctx context.Context, config domain.ProjectConfig) (string, error) {
	directory := config.MemoryDirectory
	if directory == "" {
		if defaults, ok := m.defaults.(interface {
			MemoryDirectory(context.Context) (string, error)
		}); ok {
			var err error
			directory, err = defaults.MemoryDirectory(ctx)
			if err != nil {
				return "", err
			}
		}
	}
	return directory, nil
}

package sessionmanager

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// LaunchMemories exposes only the effective scope and availability. The key
// binds the review to this daemon instance without disclosing a guessable path.
type LaunchMemories struct {
	Status string `json:"status" enum:"available,unconfigured,unsupported,unavailable"`
	Source string `json:"source,omitempty" enum:"host,project"`
	Key    string `json:"key,omitempty"`
}

func supportsMemories(worker domain.AgentHarness) bool {
	return worker.IsKnown() && worker != domain.HarnessClaudeCode
}

func (m *Manager) LaunchMemories(ctx context.Context, project domain.ProjectRecord, worker domain.AgentHarness) LaunchMemories {
	if !supportsMemories(worker) || m.chat == nil || !m.chat.SupportsChat(worker) {
		return LaunchMemories{Status: "unsupported"}
	}
	directory, err := m.memoryDirectory(ctx, project.Config)
	if err != nil {
		return LaunchMemories{Status: "unavailable"}
	}
	if directory == "" {
		return LaunchMemories{Status: "unconfigured"}
	}
	choice := m.memoryChoice(project, worker, directory)
	if _, err := memory.Prompt(ctx, directory); err != nil {
		return LaunchMemories{Status: "unavailable", Source: choice.Source}
	}
	return choice
}

func (m *Manager) memoryChoice(project domain.ProjectRecord, worker domain.AgentHarness, directory string) LaunchMemories {
	source := "host"
	if project.Config.MemoryDirectory != "" {
		source = "project"
	}
	mac := hmac.New(sha256.New, []byte(m.memoryReviewSecret))
	fmt.Fprintf(mac, "%q:%q:%q:%q", project.ID, worker, source, directory)
	return LaunchMemories{Status: "available", Source: source, Key: fmt.Sprintf("%x", mac.Sum(nil))}
}

func (m *Manager) resolveSpawnMemories(ctx context.Context, cfg *ports.SpawnConfig, project domain.ProjectRecord) error {
	if cfg.UseMemoriesOverride != nil {
		cfg.UseMemories = *cfg.UseMemoriesOverride
	} else if cfg.TaskParentID != "" && !cfg.UseMemories {
		directory, err := m.memoryDirectory(ctx, project.Config)
		if err != nil {
			return err
		}
		cfg.UseMemories = directory != "" && cfg.Harness != domain.HarnessClaudeCode
	}
	if !cfg.UseMemories {
		if cfg.ExpectedMemoryKey != "" {
			return apierr.Invalid("INVALID_MEMORY_CHOICE", "A memory review key requires useMemories enabled", nil)
		}
		return nil
	}
	if cfg.ProjectID != "" && (project.ID == "" || !project.ArchivedAt.IsZero()) {
		return domain.ErrTaskChanged
	}
	if !supportsMemories(cfg.Harness) {
		return apierr.Invalid("MEMORIES_UNSUPPORTED", "This worker cannot use AO memories. Review the worker or turn memories off", nil)
	}
	_, err := m.sessionMemoryPrompt(ctx, project, "", &promptTaskPolicy{
		UseMemories: true, Harness: cfg.Harness, ExpectedMemoryKey: cfg.ExpectedMemoryKey,
	})
	return err
}

func (m *Manager) sessionMemoryPrompt(ctx context.Context, project domain.ProjectRecord, id domain.SessionID, policy *promptTaskPolicy) (string, error) {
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
	directory, err := m.memoryDirectory(ctx, project.Config)
	if err != nil {
		return "", apierr.Conflict("MEMORIES_UNAVAILABLE", "Could not verify AO memory settings. Review the launch and try again", nil)
	}
	if policy.ExpectedMemoryKey != "" && (!project.ArchivedAt.IsZero() || m.memoryChoice(project, policy.Harness, directory).Key != policy.ExpectedMemoryKey) {
		return "", apierr.Conflict("MEMORIES_CHANGED", "AO memory settings changed. Review the launch again", nil)
	}
	if directory == "" {
		return "", apierr.Invalid("MEMORY_DIRECTORY_REQUIRED", "Configure a memory directory for this host or project before using memories", nil)
	}
	prompt, err := memory.Prompt(ctx, directory)
	if err != nil {
		return "", apierr.Invalid("MEMORY_INDEX_INVALID", "The memory folder or index is unavailable or invalid. Check memory settings on the host", nil)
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

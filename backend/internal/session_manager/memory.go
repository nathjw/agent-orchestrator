package sessionmanager

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/memory"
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
	if directory == "" {
		return "", apierr.Invalid("MEMORY_DIRECTORY_REQUIRED", "Configure a memory directory for this host or project before using memories", nil)
	}
	prompt, err := memory.Prompt(ctx, directory)
	if err != nil {
		return "", apierr.Invalid("MEMORY_INDEX_INVALID", err.Error(), nil)
	}
	return prompt, nil
}

package sessionmanager

import (
	"context"
	"errors"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ErrNotOrchestrator rejects instruction reminders for other session roles.
var ErrNotOrchestrator = errors.New("session is not a project orchestrator")

// OrchestratorInstructions uses the same builder as spawn and restore, including
// current project rules, workspace repositories, CLI guidance and artifact paths.
func (m *Manager) OrchestratorInstructions(ctx context.Context, id domain.SessionID) (string, error) {
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return "", fmt.Errorf("read orchestrator: %w", err)
	}
	if !found {
		return "", ErrNotFound
	}
	if rec.Kind != domain.KindOrchestrator || rec.ProjectID == "" {
		return "", ErrNotOrchestrator
	}
	if rec.IsTerminated {
		return "", ErrTerminated
	}
	return m.buildSystemPrompt(ctx, rec.Kind, rec.ProjectID, rec.ID, rec.RequestedOutput, domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat)
}

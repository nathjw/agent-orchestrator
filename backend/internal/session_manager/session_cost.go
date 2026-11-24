package sessionmanager

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// SessionCost reads pricing without starting, resuming or changing a provider.
func (m *Manager) SessionCost(ctx context.Context, id domain.SessionID) (domain.SessionCost, error) {
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return domain.SessionCost{}, err
	}
	if !found {
		return domain.SessionCost{}, ErrNotFound
	}
	agent, ok := m.agents.Agent(rec.Harness)
	reader, supported := agent.(ports.AgentSessionCostReader)
	if !ok || !supported || rec.Harness != domain.HarnessClaudeCode {
		return domain.SessionCost{}, nil
	}
	project, err := m.loadProject(ctx, rec.ProjectID)
	if err != nil {
		return domain.SessionCost{}, err
	}
	env, err := m.runtimeEnvChecked(rec.ID, rec.ProjectID, rec.IssueID, project.Config.Env, m.accountOverride(id), rec.Harness)
	if err != nil {
		return domain.SessionCost{}, err
	}
	m.applyImportedConfigEnv(ctx, rec, env)
	request := ports.SessionCostRequest{
		NativeSessionID: rec.Metadata.ProviderConversationID,
		DataDir:         m.dataDir, WorkspacePath: rec.Metadata.WorkspacePath, Env: env,
	}
	if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeChat {
		request.NativeSessionID = rec.Metadata.AgentSessionID
	}
	if conversations, ok := m.store.(interface {
		ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
	}); ok {
		if conversation, readErr := conversations.ConversationForSession(ctx, id); readErr == nil && conversation.SessionID == id {
			if conversation.Usage != nil && conversation.Usage.Currency == "USD" {
				request.NativeCost = conversation.Usage.Cost
			}
			limits := conversation.RateLimits
			request.SubscriptionMetered = limits != nil && (limits.PrimaryUsedPercent >= 0 || limits.SecondaryUsedPercent >= 0)
			if turns, ok := m.store.(interface {
				ListVisibleRunningTurnProviderIDs(context.Context, string) ([]string, error)
			}); ok {
				if running, turnErr := turns.ListVisibleRunningTurnProviderIDs(ctx, conversation.ID); turnErr == nil {
					request.Running = len(running) > 0
				}
			}
		}
	}
	return reader.ReadSessionCost(ctx, request)
}

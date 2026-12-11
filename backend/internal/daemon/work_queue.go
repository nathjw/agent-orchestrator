package daemon

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	settingssvc "github.com/aoagents/agent-orchestrator/backend/internal/service/settings"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

func workQueueDefaults(settings *settingssvc.Service, fallback domain.AgentHarness) func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
	return func(ctx context.Context, p domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		global, err := settings.Get(ctx)
		if err != nil {
			return domain.WorkQueueSettings{}, err
		}
		harness := p.Config.Worker.Harness
		if harness == "" {
			harness = fallback
		}
		lead := sessionmanager.EffectiveSpawnAgentConfig(ports.SpawnConfig{Harness: harness, Kind: domain.KindWorker}, p.Config)
		presets := global.GeneralAgents
		if p.Config.GeneralAgents != nil {
			presets = *p.Config.GeneralAgents
		}
		reviewer := domain.ReviewerConfig{Harness: p.Config.ResolveReviewerHarness(harness)}
		if len(p.Config.Reviewers) > 0 {
			reviewer = p.Config.Reviewers[0]
		} else {
			_, reviewer.AgentConfig = p.Config.DefaultWorkerReviewer()
		}
		return domain.WorkQueueSettings{UseMemories: harness != domain.HarnessClaudeCode && (p.Config.MemoryDirectory != "" || global.MemoryDirectory != ""), Lead: domain.RoleOverride{Harness: harness, AgentConfig: lead}, TaskAgents: presets, Reviewer: reviewer, AdditionalReviewers: p.Config.AdditionalReviewers, AutoReview: p.Config.AutoReview, Mode: domain.NormalizeSessionMode(global.DefaultSessionMode)}, nil
	}
}

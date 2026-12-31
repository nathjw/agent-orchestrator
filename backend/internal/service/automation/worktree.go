package automation

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func (s *Service) validateRestricted(ctx context.Context, rec domain.Automation) error {
	if err := s.validateProfile(ctx, rec); err != nil {
		return err
	}
	if rec.Target == domain.AutomationWorktree {
		_, err := s.previewWorktree(ctx, rec.ProjectID)
		return err
	}
	return nil
}

func (s *Service) previewWorktree(ctx context.Context, id domain.ProjectID) ([]domain.AutomationRepository, error) {
	registry, ok := s.store.(gitworktree.AutomationRegistry)
	if !ok {
		return nil, apierr.Invalid("INVALID_AUTOMATION_TARGET", "Worktree registry unavailable", nil)
	}
	plan, err := gitworktree.PlanAutomation(ctx, registry, id)
	if err != nil {
		return nil, apierr.Invalid("INVALID_AUTOMATION_TARGET", err.Error(), nil)
	}
	return plan.Repositories, nil
}

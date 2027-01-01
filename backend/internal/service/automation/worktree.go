package automation

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func (s *Service) validateRestricted(ctx context.Context, rec domain.Automation) error {
	if err := s.validateDraftGrant(ctx, rec); err != nil {
		return err
	}
	if err := s.validateAgent(ctx, rec); err != nil {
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

// WorkspaceProjects limits the picker to active Git registrations. Validate
// the selected plan on preview and save, without probing every remote.
func (s *Service) WorkspaceProjects(ctx context.Context) map[string]string {
	registry, ok := s.store.(interface {
		ListProjects(context.Context) ([]domain.ProjectRecord, error)
	})
	if !ok {
		return nil
	}
	rows, err := registry.ListProjects(ctx)
	if err != nil {
		return nil
	}
	projects := make(map[string]string)
	for _, p := range rows {
		switch p.Kind.WithDefault() {
		case domain.ProjectKindSingleRepo, domain.ProjectKindWorkspace:
			if p.ID != "" && p.ArchivedAt.IsZero() {
				projects[p.ID] = p.DisplayName
			}
		}
	}
	return projects
}

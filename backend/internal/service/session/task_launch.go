package session

import (
	"context"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

func (s *Service) TaskLaunchDefaults(ctx context.Context, project domain.ProjectID, worker domain.AgentHarness) (sessionmanager.TaskLaunchDefaults, error) {
	if err := validateLaunchProject(project); err != nil {
		return sessionmanager.TaskLaunchDefaults{}, err
	}
	p, err := s.requireProject(ctx, project)
	if err != nil {
		return sessionmanager.TaskLaunchDefaults{}, err
	}
	if !p.ArchivedAt.IsZero() {
		return sessionmanager.TaskLaunchDefaults{}, apierr.Conflict("PROJECT_ARCHIVED", "Choose an active project", nil)
	}
	defaults := sessionmanager.LaunchDefaults(p, worker)
	memories := s.manager.LaunchMemories(ctx, p, defaults.Worker)
	defaults.Memories = &memories
	return defaults, nil
}

func validateLaunchProject(project domain.ProjectID) error {
	if strings.TrimSpace(string(project)) == "" || project == standaloneSessionProject {
		return apierr.Invalid("PROJECT_ID_REQUIRED", "Choose a project", nil)
	}
	return nil
}

func (s *Service) StandaloneLaunch(ctx context.Context, worker domain.AgentHarness) sessionmanager.LaunchMemories {
	return s.manager.LaunchMemories(ctx, domain.ProjectRecord{}, worker)
}

func (s *Service) StandaloneReceipt(ctx context.Context, request string) (domain.SessionID, error) {
	return s.launchReceipt(ctx, "", request)
}

// TaskReceipt is read-only even when a request has not yet reached the store.
func (s *Service) TaskReceipt(ctx context.Context, project domain.ProjectID, request string) (domain.SessionID, error) {
	if err := validateLaunchProject(project); err != nil {
		return "", err
	}
	return s.launchReceipt(ctx, project, request)
}

func (s *Service) launchReceipt(ctx context.Context, project domain.ProjectID, request string) (domain.SessionID, error) {
	rec, found, err := s.store.GetSessionByClientRequestID(ctx, request)
	if err != nil {
		return "", err
	}
	if !found || rec.ProjectID != project || rec.Kind != domain.KindWorker || rec.TaskParentID != "" || rec.IsTaskPreparation {
		return "", nil
	}
	if project == "" && rec.ClientRequestMode != domain.SessionModeChat {
		return "", nil
	}
	if !rec.ClientRequestCommitted {
		return "", toSpawnAPIError(sessionmanager.ErrClientRequestIncomplete)
	}
	return rec.ID, nil
}

// Native automatic review uses the project roster for this worker. A selected
// workflow panel resolves and checks its own proposed agents in ResolveWorkflow.
func (s *Service) checkLaunchReviewers(ctx context.Context, project domain.ProjectConfig, worker domain.AgentHarness) error {
	seen := map[domain.ReviewerHarness]bool{}
	for _, r := range append([]domain.ReviewerConfig{project.ResolveReviewer(worker)}, project.AdditionalReviewers...) {
		if !r.Harness.IsKnown() || r.AgentConfig.Validate() != nil {
			return apierr.Invalid("INVALID_REVIEW_SETTINGS", "Check the project reviewers before starting", nil)
		}
		if s.agentReadiness == nil || seen[r.Harness] {
			continue
		}
		seen[r.Harness] = true
		ready, err := s.agentReadiness.EnsureAgentReadiness(ctx, string(r.Harness), domain.AgentReadinessPurposeLaunch)
		if err != nil {
			return err
		}
		if ready.EffectiveReadiness == domain.AgentReadinessNotReady {
			return apierr.Conflict("REVIEWER_UNAVAILABLE", "Check reviewer installation and sign-in before starting", map[string]any{"agentId": r.Harness})
		}
	}
	return nil
}

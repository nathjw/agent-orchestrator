package session

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

func (s *Service) TaskLaunchDefaults(ctx context.Context, project domain.ProjectID, worker domain.AgentHarness) (sessionmanager.TaskLaunchDefaults, error) {
	p, err := s.requireProject(ctx, project)
	if err != nil {
		return sessionmanager.TaskLaunchDefaults{}, err
	}
	if !p.ArchivedAt.IsZero() {
		return sessionmanager.TaskLaunchDefaults{}, apierr.Conflict("PROJECT_ARCHIVED", "Choose an active project", nil)
	}
	return sessionmanager.LaunchDefaults(p, worker), nil
}

// TaskReceipt is read-only even when a request has not yet reached the store.
func (s *Service) TaskReceipt(ctx context.Context, project domain.ProjectID, request string) (domain.SessionID, error) {
	rec, found, err := s.store.GetSessionByClientRequestID(ctx, request)
	if err != nil {
		return "", err
	}
	if !found || rec.ProjectID != project || rec.Kind != domain.KindWorker || rec.TaskParentID != "" {
		return "", nil
	}
	if !rec.ClientRequestCommitted {
		return "", toSpawnAPIError(sessionmanager.ErrClientRequestIncomplete)
	}
	return rec.ID, nil
}

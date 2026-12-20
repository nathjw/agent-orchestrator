package session

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// TaskAgents lists independently controlled sessions, including archived history.
func (s *Service) TaskAgents(ctx context.Context, id domain.SessionID) ([]domain.Session, error) {
	parent, err := s.GetRecord(ctx, id)
	if err != nil {
		return nil, err
	}
	if parent.TaskParentID != "" || parent.Kind != domain.KindWorker {
		return nil, apierr.Invalid("TASK_REQUIRED", "Choose a task or standalone session", nil)
	}
	recs, err := s.store.ListTaskAgentSessions(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Session, 0)
	for _, rec := range recs {
		if rec.ProjectID != parent.ProjectID || rec.TaskParentID != id {
			continue
		}
		sess, err := s.toSession(ctx, rec)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, nil
}

// ManageTaskAgent changes an extra agent without starting or replaying work.
func (s *Service) ManageTaskAgent(ctx context.Context, id domain.SessionID, action, name string) (domain.Session, error) {
	rec, err := s.GetRecord(ctx, id)
	if err != nil {
		return domain.Session{}, err
	}
	if rec.TaskParentID == "" {
		return domain.Session{}, apierr.Invalid("TASK_AGENT_REQUIRED", "Choose an additional task agent", nil)
	}
	if action == "rename" {
		if err := s.Rename(ctx, id, name); err != nil {
			return domain.Session{}, err
		}
		return s.Get(ctx, id)
	}
	manager, ok := s.manager.(interface {
		ManageTaskAgent(context.Context, domain.SessionID, string, string) (domain.SessionRecord, error)
	})
	if !ok {
		return domain.Session{}, fmt.Errorf("task agents unavailable")
	}
	rec, err = manager.ManageTaskAgent(ctx, id, action, name)
	if err != nil {
		return domain.Session{}, toAPIError(err)
	}
	return s.toSession(ctx, rec)
}

// TaskAgentTerminalHistory reads retained output without attaching a runtime.
func (s *Service) TaskAgentTerminalHistory(ctx context.Context, id domain.SessionID) (string, error) {
	rec, err := s.GetRecord(ctx, id)
	if err != nil {
		return "", err
	}
	if rec.TaskParentID == "" {
		return "", apierr.Invalid("TASK_AGENT_REQUIRED", "Choose an additional task agent", nil)
	}
	return rec.TaskAgentTerminalOutput, nil
}

// TaskAgentMutationAllowed uses the narrow durable gate rather than assembling
// a session read model on every write, or changing other controllers' reads.
func (s *Service) TaskAgentMutationAllowed(ctx context.Context, id domain.SessionID) error {
	reader, ok := s.store.(interface {
		TaskAgentInputBlocked(context.Context, domain.SessionID) (bool, error)
	})
	if !ok {
		return nil
	}
	blocked, err := reader.TaskAgentInputBlocked(ctx, id)
	if err != nil {
		return err
	}
	if blocked {
		return domain.ErrTaskAgentReadOnly
	}
	return nil
}

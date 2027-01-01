package session

import (
	"context"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func automationForbidden() error {
	return apierr.Forbidden("AUTOMATION_INVOCATION_RESTRICTED", "This operation is outside the scheduled session")
}

// Check the durable actor even for internal calls without the CLI broker.
// A supplied parent or fork source can also confer authority or history.
func (s *Service) checkOrdinaryCaller(ctx context.Context, refs ...domain.SessionID) error {
	if s.store == nil {
		return nil
	}
	actor := domain.SessionID(caller.AgentSession(ctx))
	for _, id := range append(refs, actor) {
		if id == "" {
			continue
		}
		rec, found, err := s.store.GetSession(ctx, id)
		if err != nil {
			return err
		}
		if found && rec.AutomationInvocation {
			return automationForbidden()
		}
	}
	return nil
}

// CheckAgentRoute also fences calls that reach the HTTP handler directly.
// Headers can narrow authority, but cannot authenticate an invocation.
func (s *Service) CheckAgentRoute(ctx context.Context, method, uri string) error {
	actor := caller.AgentSession(ctx)
	if actor == "" || s.store == nil {
		return nil
	}
	if caller.From(ctx) != "" && caller.From(ctx) != actor {
		return automationForbidden()
	}
	rec, found, err := s.store.GetSession(ctx, domain.SessionID(actor))
	if err != nil {
		return err
	}
	if (!found || !rec.AutomationInvocation) && !caller.HasAutomationScope(ctx) {
		return nil
	}
	if found && rec.AutomationInvocation && caller.InvocationRoute(method, uri, actor) && workerArtifactOwner(ctx, rec) {
		return nil
	}
	return automationForbidden()
}

func workerArtifactOwner(ctx context.Context, rec domain.SessionRecord) bool {
	return !rec.IsTerminated && rec.AutomationRunID != nil && rec.Metadata.ArtifactDir != "" &&
		caller.AutomationScopeMatches(ctx, string(rec.ID), string(rec.ProjectID), rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(*rec.AutomationRunID))
}

func (s *Service) ReclaimAutomation(ctx context.Context, id domain.SessionID, runID domain.AutomationRunID) error {
	manager, ok := s.manager.(interface {
		ReclaimAutomation(context.Context, domain.SessionID, domain.AutomationRunID) error
	})
	if !ok || caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return automationForbidden()
	}
	return manager.ReclaimAutomation(ctx, id, runID)
}

// PendingAutomationTurn is only for reconciliation of an already owned worker.
func (s *Service) PendingAutomationTurn(ctx context.Context, id domain.SessionID, run domain.AutomationRunID) (*domain.AutomationTurn, error) {
	manager, ok := s.manager.(interface {
		PendingAutomationTurn(context.Context, domain.SessionID, domain.AutomationRunID) (*domain.AutomationTurn, error)
	})
	if !ok || caller.HasAgentScope(ctx) || caller.From(ctx) != "" {
		return nil, automationForbidden()
	}
	return manager.PendingAutomationTurn(ctx, id, run)
}

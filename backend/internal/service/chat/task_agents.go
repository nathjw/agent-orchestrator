package chat

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// CancelTaskAgentWork runs after confirmed controller shutdown. Unlock must not
// replay a queued prompt, including one accepted just before the lock fence.
func (s *Service) CancelTaskAgentWork(ctx context.Context, id domain.SessionID) error {
	conversation, err := s.store.ConversationForSession(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNoConversation) {
			return nil
		}
		// Terminal sessions have no Chat conversation.
		rec, found, readErr := s.sessions.GetSession(ctx, id)
		if readErr == nil && found && domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeTUI {
			return nil
		}
		return err
	}
	return s.store.CancelQueuedTurns(ctx, conversation.ID, s.now(), s.now())
}

// The persistent host uses the same SQLite store. This final dispatch check
// survives daemon replacement and also protects automatic queue draining.
func (c *Controller) taskAgentExecutionAllowed(ctx context.Context) error {
	id := c.sessionID
	if c.reviewID != "" {
		owner, ok := c.store.(interface {
			GetReviewByID(context.Context, string) (domain.Review, bool, error)
		})
		if !ok {
			return nil
		}
		review, found, err := owner.GetReviewByID(ctx, c.reviewID)
		if err != nil {
			return err
		}
		if !found {
			return ports.ErrSessionNotFound
		}
		id = review.SessionID
	}
	reader, ok := c.store.(interface {
		GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	})
	if !ok {
		return nil
	}
	rec, found, err := reader.GetSession(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return ports.ErrSessionNotFound
	}
	if owner := c.scheduled; owner != nil {
		if !rec.AutomationInvocation || rec.IsTerminated || !rec.ProvisionState.IsProvisioning() ||
			rec.AutomationRunID == nil || *rec.AutomationRunID != *owner.AutomationRunID ||
			rec.Metadata.ControllerGeneration != c.generation || rec.Harness != owner.Harness ||
			rec.Metadata.Permissions != owner.Metadata.Permissions || c.Settings().ApprovalMode != rec.Metadata.Permissions ||
			!launchApprovalMatches(ctx, rec.Harness, c.conv, rec.Metadata.Permissions, true) {
			return ErrApprovalChanged
		}
		return nil
	}
	if rec.ExecutionBlocked() {
		return domain.ErrTaskAgentReadOnly
	}
	if rec.TaskParentID == "" {
		return nil
	}
	parent, found, err := reader.GetSession(ctx, rec.TaskParentID)
	if err != nil {
		return err
	}
	if !found || parent.IsTerminated {
		return domain.ErrTaskAgentReadOnly
	}
	return nil
}

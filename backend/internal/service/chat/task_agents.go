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
	if c.scheduled != nil {
		return c.checkScheduledOpening(ctx, rec, "")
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

// Only the invocation fence can be lifted for the controller's own run.
func (c *Controller) scheduledOwnerMatches(rec domain.SessionRecord) bool {
	owner := c.scheduled
	if owner == nil || !rec.AutomationInvocation || rec.IsTerminated || rec.ID != owner.ID ||
		!rec.CreatedAt.Equal(owner.CreatedAt) || owner.AutomationRunID == nil || rec.AutomationRunID == nil ||
		*rec.AutomationRunID != *owner.AutomationRunID || rec.Metadata.ControllerGeneration != c.generation {
		return false
	}
	rec.AutomationInvocation = false
	return !rec.ExecutionBlocked()
}

// checkScheduledOpening verifies the controller on every dispatch boundary.
// After reservation the startup integration must also prove the exact turn.
func (c *Controller) checkScheduledOpening(ctx context.Context, rec domain.SessionRecord, turnID string) error {
	owner := c.scheduled
	if !c.scheduledOwnerMatches(rec) || !rec.ProvisionState.IsProvisioning() || rec.Harness != owner.Harness ||
		rec.Metadata.Permissions != owner.Metadata.Permissions || c.Settings().ApprovalMode != rec.Metadata.Permissions ||
		!launchApprovalMatches(ctx, rec.Harness, c.conv, rec.Metadata.Permissions, true) {
		return ErrApprovalChanged
	}
	if turnID != "" {
		run, err := c.scheduledRun(ctx, rec)
		if err != nil {
			return err
		}
		if run.Status != domain.AutomationRunSpawning || run.ChatTurnID != turnID {
			return domain.ErrTaskAgentReadOnly
		}
	}
	return nil
}

func (c *Controller) scheduledRun(ctx context.Context, rec domain.SessionRecord) (domain.AutomationRun, error) {
	reader, ok := c.store.(interface {
		GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
	})
	if !ok || !c.scheduledOwnerMatches(rec) {
		return domain.AutomationRun{}, domain.ErrTaskAgentReadOnly
	}
	run, found, err := reader.GetAutomationRun(ctx, *rec.AutomationRunID)
	if err != nil {
		return domain.AutomationRun{}, err
	}
	if !found || !run.Restricted() || run.StopRequested || run.TurnResult != "" ||
		run.ChatTurnID == "" || (run.SessionID != nil && *run.SessionID != rec.ID) ||
		(run.Status != domain.AutomationRunSpawning && run.Status != domain.AutomationRunRunning) {
		return domain.AutomationRun{}, domain.ErrTaskAgentReadOnly
	}
	return run, nil
}

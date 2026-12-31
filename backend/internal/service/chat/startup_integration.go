package chat

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Called under sendMu before any provider prompt reservation. Queue draining
// takes the same path as direct sends, and Stop can cancel the bounded work
// without waiting for sendMu. No prompt is ever replayed by recovery.
func (c *Controller) prepareStartupIntegration(ctx context.Context, turnID string, msg ports.ChatUserMessage) error {
	preparer, ok := c.conv.(ports.ChatStartupIntegrationPreparer)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c.mu.Lock()
	c.startupCancel = cancel
	c.mu.Unlock()
	defer func() { c.mu.Lock(); c.startupCancel = nil; c.mu.Unlock() }()
	guard := func(ctx context.Context, history []ports.ChatEvent) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		// Interface drain deliberately dispatches already accepted queue rows.
		// Match drainLockedWithLimit; all other handoffs still fence dispatch.
		handoffBlocked := c.handoff != controllerHandoffNone && c.handoff != controllerHandoffInterfaceDrain
		blocked := c.explicitClose || c.terminating || c.interrupts > 0 || handoffBlocked || c.pendingTurnID != "" || c.compactionPending
		c.mu.Unlock()
		if blocked {
			return ErrControllerHandoff
		}
		if err := c.taskAgentExecutionAllowed(ctx); err != nil {
			return err
		}
		reader, ok := c.store.(interface {
			GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
		})
		if !ok {
			return ports.ErrChatRecoveryInconclusive
		}
		rec, found, err := reader.GetSession(ctx, c.sessionID)
		if err != nil {
			return err
		}
		if !found || rec.IsTerminated || rec.Metadata.ControllerGeneration != c.generation {
			return domain.ErrTaskAgentReadOnly
		}
		if rec.ExecutionBlocked() {
			if !rec.AutomationInvocation || turnID == "" {
				return domain.ErrTaskAgentReadOnly
			}
			if err := c.checkScheduledOpening(ctx, rec, turnID); err != nil {
				return err
			}
		}
		candidate, err := c.store.TurnByID(ctx, turnID)
		if err != nil {
			return err
		}
		if candidate.ProviderTurnID != "" || (candidate.State != domain.TurnStateQueued && candidate.State != domain.TurnStateRunning) {
			return ErrControllerHandoff
		}
		running, err := c.store.ListVisibleRunningTurnProviderIDs(ctx, c.conversation.ID)
		if err != nil {
			return err
		}
		// A claimed queue batch may already be running locally, but has not
		// crossed the provider boundary. Only this exact candidate is exempt.
		onlyCandidate := len(running) == 1 && running[0] == "" && candidate.State == domain.TurnStateRunning
		if len(running) > 0 && !onlyCandidate {
			return ports.ErrChatHistoryUnsettled
		}

		if pending, err := c.store.HasPendingConversationInteractions(ctx, c.conversation.ID); err != nil {
			return err
		} else if pending {
			return ports.ErrChatHistoryUnsettled
		}
		if held, err := c.pauseInputHeld(ctx, msg); err != nil {
			return err
		} else if held {
			return ErrCooperativePauseHeld
		}
		if rec.TaskParentID != "" {
			parent, found, err := reader.GetSession(ctx, rec.TaskParentID)
			if err != nil {
				return err
			}
			if !found || parent.IsTerminated || parent.ExecutionBlocked() {
				return domain.ErrTaskAgentReadOnly
			}
		}
		if history != nil {
			if c.continuationReader == nil {
				return ports.ErrChatHistoryUnavailable
			}
			rows, err := c.continuationReader.LoadConversationSnapshot(ctx, c.conversation.ID)
			if err != nil {
				return err
			}
			checkpoint := nativeHistoryCheckpoint{harness: c.harness}
			checkpoint.captureAOHighWater(c.sessionID, rows.Turns, rows.Messages, rows.Activities)
			if mismatch := checkpoint.mismatches(history, rows.Turns, rows.Messages, rows.Activities); len(mismatch) > 0 {
				return fmt.Errorf("%w: DSH native checkpoint mismatch: %v", ports.ErrChatHistoryUnavailable, mismatch)
			}
		}
		return nil
	}
	if err := preparer.PrepareStartupIntegration(ctx, msg.Settings, guard); err != nil {
		return err
	}
	return guard(ctx, nil)
}

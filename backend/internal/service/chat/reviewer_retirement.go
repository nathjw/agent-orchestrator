package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const reviewRetirementAttempts = 5
const reviewRetirementManualMessage = "Automatic reviewer shutdown could not be confirmed; Resume or archive to retry cleanup"

type reviewRetirementStore interface {
	AdmitReviewChatRetirement(context.Context, string, string, string, time.Time) (bool, error)
	GetReviewChatRetirement(context.Context, string) (domain.ReviewChatRetirement, bool, error)
	ClaimReviewChatRetirement(context.Context, domain.ReviewChatRetirement, time.Time, time.Time) (bool, error)
	FinishReviewChatRetirement(context.Context, domain.ReviewChatRetirement, string, string, time.Time) (bool, error)
	CancelReviewChatRetirement(context.Context, string, string) error
}

// Caller holds the owner's start/stop gate. A journal entry is proof of prior
// admission, never permission to stop an arbitrary detached host.
func (s *Service) retryReviewRetirement(ctx context.Context, owner domain.ConversationOwner, controller *Controller, op domain.ReviewChatRetirement, journal reviewRetirementStore) (bool, error) {
	if controller != nil {
		controller.mu.Lock()
		matching := controller.generation == op.ControllerGeneration &&
			(controller.state == ports.ChatControllerStopped || controller.handoff == controllerHandoffRetire)
		controller.mu.Unlock()
		if !matching {
			if err := journal.CancelReviewChatRetirement(ctx, owner.ID, op.ControllerGeneration); err != nil {
				return false, err
			}
			return false, ports.ErrChatRecoveryInconclusive
		}
	}
	reader, ok := s.store.(reviewerConversationStore)
	if !ok {
		return false, errors.New("reviewer conversation store is unavailable")
	}
	conversation, err := reader.ConversationForReview(ctx, owner.ID)
	if err != nil {
		return false, err
	}
	if pending, err := s.conversationWorkPending(ctx, conversation.ID); err != nil || pending {
		if err != nil {
			return false, err
		}
		return false, journal.CancelReviewChatRetirement(ctx, owner.ID, op.ControllerGeneration)
	}
	if op.State == "confirmed" {
		return true, nil
	}
	if op.State == "failed" || s.now().Before(op.RetryAt) {
		return false, ports.ErrChatRecoveryInconclusive
	}
	if op.Attempts >= reviewRetirementAttempts {
		_, err := journal.FinishReviewChatRetirement(ctx, op, "failed", retirementManualError(op.LastError), s.now())
		if err != nil {
			return false, err
		}
		return false, ports.ErrChatRecoveryInconclusive
	}
	claimed, err := s.claimReviewRetirement(ctx, &op, journal)
	if err != nil || !claimed {
		if err != nil {
			return false, err
		}
		return false, ports.ErrChatRecoveryInconclusive
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err = s.stopOwnedProviderHost(stopCtx, providerHostID(StartConfig{Owner: owner}), op.HostIdentity)
	if err == nil && controller != nil {
		select {
		case <-controller.stopped:
		case <-stopCtx.Done():
			err = stopCtx.Err()
		}
	}
	return s.finishReviewRetirement(ctx, op, err, journal)
}

func (s *Service) claimReviewRetirement(ctx context.Context, op *domain.ReviewChatRetirement, journal reviewRetirementStore) (bool, error) {
	delay := 5 * time.Minute
	if op.Attempts >= 0 && op.Attempts < 3 {
		delay = time.Minute << op.Attempts
	}
	claimed, err := journal.ClaimReviewChatRetirement(ctx, *op, s.now(), s.now().Add(delay))
	if claimed && err == nil {
		op.Attempts++
	}
	return claimed, err
}

func (s *Service) finishReviewRetirement(ctx context.Context, op domain.ReviewChatRetirement, stopErr error, journal reviewRetirementStore) (bool, error) {
	state, message := "confirmed", ""
	if stopErr != nil {
		state, message = "pending", stopErr.Error()
		if op.Attempts >= reviewRetirementAttempts || errors.Is(stopErr, ports.ErrChatProviderHostChanged) {
			stopErr = fmt.Errorf("%s: %w", reviewRetirementManualMessage, stopErr)
			state, message = "failed", stopErr.Error()
		}
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	applied, err := journal.FinishReviewChatRetirement(recordCtx, op, state, message, s.now())
	if err != nil {
		return false, errors.Join(stopErr, err)
	}
	if !applied {
		return false, ports.ErrChatRecoveryInconclusive
	}
	return stopErr == nil, stopErr
}

func retirementManualError(cause string) string {
	return fmt.Sprintf("%s: %s", reviewRetirementManualMessage, cause)
}

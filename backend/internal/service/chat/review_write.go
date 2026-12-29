package chat

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var ErrReviewChanged = errors.New("review pass, conversation or active turn changed")

// ReviewTarget carries a confirmation through to the exact controller used
// for the mutation. Older desktop clients identify just the review owner.
type ReviewTarget struct {
	ReviewID, ConversationID, TurnID, ProviderTurnID string
}

func (s *Service) reviewController(target ReviewTarget) (*Controller, error) {
	ctrl, err := s.ControllerForOwner(domain.ReviewConversationOwner(target.ReviewID))
	if err != nil {
		return nil, err
	}
	if target.ConversationID != "" && ctrl.ConversationID() != target.ConversationID {
		return nil, ErrReviewChanged
	}
	return ctrl, nil
}

func (s *Service) SendForReview(ctx context.Context, target ReviewTarget, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	ctrl, err := s.reviewController(target)
	if err != nil {
		return domain.ConversationTurn{}, err
	}
	return sendToOwner(ctx, ctrl, msg)
}

func (s *Service) SetTurnSettingsForReview(ctx context.Context, target ReviewTarget, settings domain.ConversationSettings) (domain.ConversationSettings, error) {
	ctrl, err := s.reviewController(target)
	if err != nil {
		return domain.ConversationSettings{}, err
	}
	return s.setTurnSettings(ctx, ctrl, domain.ReviewConversationOwner(target.ReviewID), settings, settings.ApprovalMode == "")
}

func (s *Service) InterruptForReview(ctx context.Context, target ReviewTarget) error {
	if target.ConversationID != "" && (target.TurnID == "" || target.ProviderTurnID == "") {
		return ErrReviewChanged
	}
	ctrl, err := s.reviewController(target)
	if err != nil {
		return err
	}
	return ctrl.interrupt(ctx, target.TurnID, target.ProviderTurnID)
}

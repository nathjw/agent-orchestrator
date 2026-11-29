package coordination

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func (s *Service) resultMetadata(ctx context.Context, w domain.CoordinationWork) *domain.MessageMetadata {
	intent := domain.MessageIntentResponseResult
	if len(w.AfterRequests) > 0 {
		intent = domain.MessageIntentCombinedResult
	}
	m := domain.NewMessageMetadata(domain.MessageSourceResult, domain.CoordinationWakeDeliveryID(w.ID), domain.MessagePurpose{Intent: intent}, domain.DaemonMessageIdentity())
	m.RequestID, m.ReplyTo = w.ID, domain.CoordinationWorkDeliveryID(w.ID)
	m.RelatedRequestIDs = w.AfterRequests
	m.RequestedTurnOutcome = domain.RequestedTurnOutcome(w.Outcome)
	m.Result = &domain.MessageResultContext{Text: domain.BoundCoordinationText(w.ResultExcerpt, 1600), Diagnostic: domain.BoundCoordinationText(w.ErrorMessage, 1000), Artifacts: w.Artifacts, Children: w.Dependencies}
	if rec, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID); err == nil && found {
		identity := domain.SessionMessageIdentity(rec)
		m.Subject = &identity
	}
	if rec, found, err := s.d.Store.GetSession(ctx, w.CallerSessionID); err == nil && found {
		identity := domain.SessionMessageIdentity(rec)
		m.Recipient = &identity
	}
	return m
}

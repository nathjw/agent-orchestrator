package chat

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (s *Service) resolveMessageMetadata(ctx context.Context, target domain.SessionID, msg ports.ChatUserMessage) ports.ChatUserMessage {
	if msg.MessageMetadata == nil && msg.SenderSessionID != "" && !msg.AuthoredByUser {
		// A resolved cooperative sender is required. Text alone is never evidence.
		if s.sessions == nil {
			return msg
		}
		sender, found, err := s.sessions.GetSession(ctx, domain.SessionID(msg.SenderSessionID))
		if err != nil || !found {
			return msg
		}
		msg.MessageMetadata = domain.NewMessageMetadata(domain.MessageSourceAgent, msg.ClientMessageID, msg.Purpose, domain.SessionMessageIdentity(sender))
		msg.MessageMetadata.Sender = &msg.MessageMetadata.Emitter
	}
	if msg.MessageMetadata != nil && msg.MessageMetadata.Recipient == nil && s.sessions != nil {
		if rec, found, err := s.sessions.GetSession(ctx, target); err == nil && found {
			captured := *msg.MessageMetadata
			identity := domain.SessionMessageIdentity(rec)
			captured.Recipient = &identity
			msg.MessageMetadata = &captured
		}
	}
	return msg
}

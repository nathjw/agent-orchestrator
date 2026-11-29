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

// InitialChatPrompt preserves the accepted child identity and actual author.
// Its existing queue/controller path still owns admission and provider work.
func (s *Service) InitialChatPrompt(ctx context.Context, id domain.SessionID, text string, metadata *domain.MessageMetadata, queued bool) (string, error) {
	// Keep the opening task prompt's existing recovery semantics: manual retry
	// and usage-limit auto-resume require the legacy human origin. Structured
	// metadata and sender fields independently record the actual agent author.
	msg := ports.ChatUserMessage{Text: text, Origin: domain.MessageOriginHuman, MessageMetadata: metadata, ClientMessageID: metadata.ID}
	if metadata.Sender != nil {
		msg.SenderSessionID = string(metadata.Sender.SessionID)
		msg.SenderProjectID = string(metadata.Sender.ProjectID)
		msg.SenderDisplayName = metadata.Sender.DisplayName
	}
	if queued {
		turn, err := s.QueueUserMessage(ctx, id, msg)
		return turn.ID, err
	}
	controller, err := s.Controller(id)
	if err != nil {
		return "", err
	}
	turn, err := controller.Send(ctx, msg)
	return turn.ID, err
}

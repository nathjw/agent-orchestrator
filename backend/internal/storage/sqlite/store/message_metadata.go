package store

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

func messageMetadataJSON(msg domain.ConversationMessage) string {
	if msg.MessageMetadata == nil {
		return ""
	}
	metadata := *msg.MessageMetadata
	if metadata.ID == "" {
		metadata.ID = msg.ClientMessageID
		if metadata.ID == "" {
			metadata.ID = msg.ID
		}
	}
	return metadata.JSON()
}

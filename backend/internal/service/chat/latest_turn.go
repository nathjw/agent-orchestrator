package chat

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type latestConversationTurnReader interface {
	LatestConversationTurn(context.Context, string) (domain.ConversationTurn, error)
}

package chat

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// ErrCooperativePauseHeld leaves automation deferred at a checkpoint.
var ErrCooperativePauseHeld = errors.New("automated input is held by a cooperative checkpoint pause")

// WithPauseBoundary serializes checkpoint acknowledgement with provider input.
// It never starts or restores a controller just to change a durable pause.
func (s *Service) WithPauseBoundary(ctx context.Context, id domain.SessionID, action func() error) error {
	c, err := s.Controller(id)
	if err != nil {
		return action()
	}
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return action()
}

func (c *Controller) pauseInputHeld(ctx context.Context, msg ports.ChatUserMessage) (bool, error) {
	if msg.Origin != domain.MessageOriginAutomation || msg.AuthoredByUser || c.reviewID != "" {
		return false, nil
	}
	if store, ok := c.store.(interface {
		CooperativePauseInputHeld(context.Context, domain.SessionID, string) (bool, error)
	}); ok {
		return store.CooperativePauseInputHeld(ctx, c.sessionID, msg.ClientMessageID)
	}
	return false, nil
}

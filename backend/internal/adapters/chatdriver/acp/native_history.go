package acp

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Embedding the concrete conversation preserves provider termination, deferred
// dispatch, acknowledgement and live-reconnection contracts.
type nativeHistoryConversation struct {
	*conversation
	read func(context.Context) ([]ports.ChatEvent, error)
}

func (d *Driver) withNativeHistory(c *conversation, cfg LaunchConfig) ports.ChatConversation {
	if d.cfg.NativeHistory == nil {
		return c
	}
	return &nativeHistoryConversation{conversation: c, read: func(ctx context.Context) ([]ports.ChatEvent, error) {
		events, err := d.cfg.NativeHistory(ctx, cfg, c.ProviderConversationID())
		if err != nil {
			return nil, err
		}
		for i := range events {
			events[i].ProviderItemID = c.providerItemID(events[i].ProviderItemID)
		}
		return events, nil
	}}
}
func (c *nativeHistoryConversation) Capabilities() ports.ChatCapabilities {
	caps := cloneCapabilities(c.conversation.Capabilities())
	caps[ports.ChatCapabilityHistory] = true
	return caps
}
func (c *nativeHistoryConversation) ReadHistory(ctx context.Context) ([]ports.ChatEvent, error) {
	return c.read(ctx)
}
func (c *nativeHistoryConversation) RefreshHistory(ctx context.Context) ([]ports.ChatEvent, error) {
	return c.read(ctx)
}

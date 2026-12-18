package chat

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// An optional persistence capability keeps inspection out of execution/idle
// accounting and leaves focused upstream controller fakes unchanged.
func (c *Controller) recordUsageSample(ctx context.Context, event ports.ChatUsage, usage domain.ConversationUsage) {
	store, ok := c.store.(interface {
		RecordConversationUsageSample(context.Context, domain.ConversationUsageSample) error
	})
	if !ok {
		return
	}
	c.mu.Lock()
	owner := domain.SessionConversationOwner(c.sessionID)
	if c.reviewID != "" {
		owner = domain.ReviewConversationOwner(c.reviewID)
	}
	turnID := c.sendingTurnID
	if c.harness == domain.HarnessClaudeCode {
		// sendingTurnID can still name a previous human send after the queue
		// drains. Never assign idle samples to that stale prompt.
		turnID = c.usageTurnID
	}
	sample := domain.ConversationUsageSample{ConversationID: c.conversation.ID, Owner: owner, BranchID: c.conversation.ActiveBranchID, TurnID: turnID, ControllerGeneration: c.generation, Harness: c.harness, ModelID: c.settings.Model,
		SourceEpoch: event.SourceEpoch, EpochKnown: c.harness == domain.HarnessClaudeCode && strings.HasPrefix(event.SourceEpoch, "claude-sdk:"),
		SampledAt: event.ObservedAt, ContextReported: event.ContextKnown || event.ContextUsed != 0 || event.ContextWindow != 0, CostReported: event.Cost != nil, Usage: usage, ContextDetails: event.ContextDetails}
	c.mu.Unlock()
	if sample.SampledAt.IsZero() {
		sample.SampledAt = c.now()
	}
	// Replayed notifications in the same provider counter lifetime are the same
	// fact. Captured time is deliberately outside the content identity.
	identity := sample
	identity.SampledAt = time.Time{}
	if identity.EpochKnown {
		identity.ControllerGeneration = ""
	}
	data, err := json.Marshal(identity)
	if err != nil {
		return
	}
	sample.ID = fmt.Sprintf("usage:%x", sha256.Sum256(data))
	if err := store.RecordConversationUsageSample(ctx, sample); err != nil {
		c.log.Warn("usage observation was not retained", "conversationId", c.conversation.ID, "error", err)
	}
}

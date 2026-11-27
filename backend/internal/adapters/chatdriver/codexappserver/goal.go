package codexappserver

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/codexappserver/codexproto"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/goaldetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func codexGoalEvent(threadID string, goal *codexproto.ThreadGoal) ports.ChatEvent {
	var neutral *domain.ConversationGoal
	if goal != nil {
		neutral = &domain.ConversationGoal{
			Objective: goal.Objective, Status: string(goal.Status), TokensUsed: &goal.TokensUsed,
			TokenBudget: goal.TokenBudget, TimeUsedSeconds: &goal.TimeUsedSeconds,
		}
	}
	event := goaldetail.Event(neutral)
	event.ProviderConversationID = threadID
	return event
}

// Goal state is separate from thread/read history. Best effort for older Codex
// builds: an unavailable goal read must not make an otherwise resumable thread
// unavailable. A failed read never clears previously recorded state.
func (c *conversation) readGoal(ctx context.Context) *ports.ChatEvent {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var raw json.RawMessage
	if err := c.conn.request(ctx, codexproto.MethodThreadGoalGet, codexproto.ThreadGoalGetParams{ThreadID: c.threadID}, &raw); err != nil {
		c.log.Debug("Codex goal read unavailable", "err", err)
		return nil
	}
	var response struct {
		Goal json.RawMessage `json:"goal"`
	}
	if json.Unmarshal(raw, &response) != nil || len(response.Goal) == 0 {
		return nil
	}
	var goal *codexproto.ThreadGoal
	if json.Unmarshal(response.Goal, &goal) != nil || (goal != nil && (strings.TrimSpace(goal.Objective) == "" || goal.Status == "" || goal.ThreadID != c.threadID)) {
		return nil
	}
	event := codexGoalEvent(c.threadID, goal)
	// This is a new observation, not a historical mutation with a native ID.
	// Keep its identity on the returned replay batch, but never deduplicate later
	// reads by payload: active -> clear -> active -> clear can repeat identical
	// snapshots, and each must advance the durable current state in that order.
	event.ProviderEventID = historyEventID(c.threadID, "goal-observation", event.ProviderItemID)
	return &event
}

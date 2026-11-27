package acp

import (
	"encoding/json"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/goaldetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Claude ACP 0.70.0 publishes session_info_update._meta.goal (including null).
// Other ACP bridges may publish the same provider-neutral extension. Missing or
// malformed metadata is not evidence that a goal was cleared.
func goalMetadataEvent(meta map[string]any) (ports.ChatEvent, bool) {
	raw, present := meta["goal"]
	if !present {
		return ports.ChatEvent{}, false
	}
	if raw == nil {
		return goaldetail.Event(nil), true
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return ports.ChatEvent{}, false
	}
	var snapshot struct {
		Objective  string `json:"objective"`
		Status     string `json:"status"`
		Iterations *int64 `json:"iterations"`
		LastReason string `json:"lastReason"`
	}
	if json.Unmarshal(encoded, &snapshot) != nil || strings.TrimSpace(snapshot.Objective) == "" || snapshot.Status == "" {
		return ports.ChatEvent{}, false
	}
	return goaldetail.Event(&domain.ConversationGoal{
		Objective: snapshot.Objective, Status: snapshot.Status, Reason: snapshot.LastReason, Rounds: snapshot.Iterations,
	}), true
}

// DSH ACP exposes committed goal tool results as JSON text content. Only a
// successful, exact native goal tool receipt is evidence; never its arguments,
// a pending call, a plan, or arbitrary prose containing a goal-shaped object.
func (c *conversation) dshGoalEvent(tool *toolState) (ports.ChatEvent, bool) {
	if c.harness != domain.HarnessDeepSeek || tool.status != "completed" ||
		(tool.title != "get_goal" && tool.title != "create_goal" && tool.title != "update_goal") {
		return ports.ChatEvent{}, false
	}
	for _, content := range tool.content {
		if content.Content == nil {
			continue
		}
		text := contentText(content.Content.Content)
		var receipt struct {
			Goal       json.RawMessage `json:"goal"`
			Activation string          `json:"activation"`
		}
		if json.Unmarshal([]byte(text), &receipt) != nil || len(receipt.Goal) == 0 {
			continue
		}
		if string(receipt.Goal) == "null" {
			return goaldetail.Event(nil), true
		}
		var native struct {
			ID            string `json:"id"`
			Objective     string `json:"objective"`
			Phase         string `json:"phase"`
			RoundsStarted *int64 `json:"roundsStarted"`
			MaxGoalRounds *int64 `json:"maxGoalRounds"`
			BlockedReason struct {
				Message string `json:"message"`
			} `json:"blockedReason"`
		}
		if json.Unmarshal(receipt.Goal, &native) != nil || native.ID == "" || strings.TrimSpace(native.Objective) == "" || native.Phase == "" {
			continue
		}
		return goaldetail.Event(&domain.ConversationGoal{
			Objective: native.Objective, Status: native.Phase, Reason: native.BlockedReason.Message,
			Rounds: native.RoundsStarted, MaxRounds: native.MaxGoalRounds, Activation: receipt.Activation,
		}), true
	}
	return ports.ChatEvent{}, false
}

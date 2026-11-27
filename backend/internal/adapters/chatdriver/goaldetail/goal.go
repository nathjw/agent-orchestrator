// Package goaldetail carries bounded, provider-neutral goal facts over the
// existing durable activity stream. Completed rows survive turn settlement.
package goaldetail

import (
	"encoding/json"
	"strings"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/commanddetail"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Event records a snapshot or an explicit clear. Each observation has its own
// position so later clears and provider boundaries cannot be overtaken by an
// update to an older activity. Callers must validate provider payloads first.
func Event(goal *domain.ConversationGoal) ports.ChatEvent {
	if goal != nil {
		bounded := *goal
		bounded.Objective = commanddetail.Head(strings.TrimSpace(bounded.Objective), 32768)
		bounded.Reason = commanddetail.Head(strings.TrimSpace(bounded.Reason), 8192)
		goal = &bounded
	}
	detail, _ := json.Marshal(struct {
		Event string                   `json:"event"`
		Goal  *domain.ConversationGoal `json:"goal"`
	}{"goal.updated", goal})
	return ports.ChatEvent{
		Kind: ports.ChatEventActivityCompleted, ProviderItemID: "goal:" + uuid.NewString(),
		ActivityKind: domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusCompleted,
		Summary: "Goal updated", Detail: detail,
	}
}

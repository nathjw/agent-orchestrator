package deepseekharness

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/activitystate"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Ready establishes terminal identity/idle state without inventing a completed
// turn when opening an already persisted conversation without a new prompt.
func DeriveActivityState(event string, payload []byte) (domain.ActivityState, bool) {
	if event == "ready" {
		return domain.ActivityIdle, true
	}
	return activitystate.StandardDeriveActivityState(event, payload)
}

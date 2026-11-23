package deepseekharness

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/activitystate"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// DeriveActivityState treats readiness as idle without inventing a completed
// turn when opening an already persisted conversation without a new prompt.
func DeriveActivityState(event string, payload []byte) (domain.ActivityState, bool) {
	if event == "ready" || event == "stop-failure" || event == "interrupt" {
		return domain.ActivityIdle, true
	}
	return activitystate.StandardDeriveActivityState(event, payload)
}

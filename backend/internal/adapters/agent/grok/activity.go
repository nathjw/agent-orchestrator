package grok

import (
	"encoding/json"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// hookFacts are the fields AO needs to classify a Grok callback. Grok writes
// camelCase keys and aliases only some of them to snake_case.
type hookFacts struct {
	SubagentType     string `json:"subagentType"`
	NotificationType string `json:"notificationType"`
}

func parseHookFacts(payload []byte) hookFacts {
	var facts hookFacts
	_ = json.Unmarshal(payload, &facts)
	return facts
}

// DeriveActivityState maps an installed Grok hook onto AO activity. A subagent
// runs the same hooks under its own session, so its events never describe the
// main turn.
func DeriveActivityState(event string, payload []byte) (domain.ActivityState, bool) {
	facts := parseHookFacts(payload)
	if facts.SubagentType != "" {
		return "", false
	}
	switch event {
	case "user-prompt-submit", "pre-tool-use", "post-tool-use", "post-tool-use-failure":
		return domain.ActivityActive, true
	case "stop", "stop-failure", "interrupt":
		return domain.ActivityIdle, true
	case "notification":
		switch facts.NotificationType {
		case "permission_prompt":
			return domain.ActivityBlocked, true
		case "idle_prompt":
			return domain.ActivityIdle, true
		}
		return "", false
	case "session-end":
		return domain.ActivityExited, true
	default:
		return "", false
	}
}

// IdentifiesMainSession reports whether a callback's session ID is the one AO
// resumes. Subagent events carry the child's ID, and a notification does not
// say which session raised it.
func IdentifiesMainSession(event string, payload []byte) bool {
	return event != "notification" && parseHookFacts(payload).SubagentType == ""
}

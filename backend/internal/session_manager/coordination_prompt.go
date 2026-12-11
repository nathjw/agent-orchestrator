package sessionmanager

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

func taskAgentLeadPrompt(parent domain.SessionID) string {
	return "Task lead: " + string(parent) + ". Return results and registered file links in your final response; the daemon delivers the callback. No routine pings or ao report. Read `ao guide coordination` only when a blocker/decision requires messaging the lead."
}

const deterministicCoordinationPrompt = "## Coordination\n\nRun ao from PATH through your shell tool; AO_PROJECT_ID and AO_SESSION_ID identify this session. Before delegation, messaging or joins read `ao guide coordination`; before cooperative pauses read `ao guide checkpoints`. Respect explicit stop, lock, archive and pause boundaries. Completion callbacks are automatic and prove only that the requested turn ended. Do independent work or end your turn after dispatch; never poll, sleep or start a waiter for another agent. Do not send routine pings."

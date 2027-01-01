package sessionmanager

import "github.com/aoagents/agent-orchestrator/backend/internal/domain"

func taskAgentLeadPrompt(parent domain.SessionID) string {
	return "Task lead: " + string(parent) + ". Return results and registered file links in your final response; the daemon delivers the callback. No routine pings or ao report. Read `ao guide coordination` only when a blocker/decision requires messaging the lead."
}

const deterministicCoordinationPrompt = "Run ao via shell PATH (AO_PROJECT_ID, AO_SESSION_ID). For delegation, messages or joins use `ao guide coordination`. For pauses use `ao guide checkpoints`. Respect explicit stop, lock, archive and pause. Completion callbacks are automatic and mean only that a turn ended. After dispatch work independently or end your turn, never poll, sleep or start a waiter."

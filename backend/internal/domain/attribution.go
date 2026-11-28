package domain

import "time"

// SessionCreator identifies unattended starts for automatic-spawn admission.
type SessionCreator string

// Session creators.
const (
	// SessionCreatedByUser is a person acting through the desktop app, the
	// mobile app, or the `ao` CLI outside any AO session.
	SessionCreatedByUser SessionCreator = "user"
	// SessionCreatedByOrchestrator is an AO orchestrator session running
	// `ao spawn`.
	SessionCreatedByOrchestrator SessionCreator = "orchestrator"
	// SessionCreatedByScheduled is an occurrence of a scheduled automation.
	SessionCreatedByScheduled SessionCreator = "scheduled"
	// SessionCreatedByAutomation is any other unattended source: tracker issue
	// intake, or a worker session spawning another session.
	SessionCreatedByAutomation SessionCreator = "automation"
)

// Valid reports whether c is one of the known creators.
func (c SessionCreator) Valid() bool {
	switch c {
	case SessionCreatedByUser, SessionCreatedByOrchestrator, SessionCreatedByScheduled, SessionCreatedByAutomation:
		return true
	}
	return false
}

// AutoSpawnPause reports that automatic starts (tracker intake, schedules)
// for one project and harness stopped after repeated identical failures.
// Message is the API message the last failure answered with; it is shown
// only in the local desktop and never exported.
type AutoSpawnPause struct {
	Harness   AgentHarness `json:"harness"`
	Model     string       `json:"model,omitempty"`
	Effort    string       `json:"effort,omitempty"`
	Kind      string       `json:"kind,omitempty"`
	ErrorCode string       `json:"errorCode"`
	Message   string       `json:"message"`
	Failures  int          `json:"failures"`
	PausedAt  time.Time    `json:"pausedAt"`
}

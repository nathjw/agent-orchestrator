package sessionmanager

import (
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type terminalSubmission struct {
	launchID  string
	runtimeID string
	harness   domain.AgentHarness
	at        time.Time
}

// RecordTerminalSubmission is called by the shared pane guard after a write,
// under its input lease. Even a failed write may have reached the provider, so
// only a causally newer idle observation can make subsequent archival safe.
func (m *Manager) RecordTerminalSubmission(rec domain.SessionRecord) {
	m.agentOpMu.Lock()
	defer m.agentOpMu.Unlock()
	if m.terminalSubmissions == nil {
		m.terminalSubmissions = make(map[domain.SessionID]terminalSubmission)
	}
	m.terminalSubmissions[rec.ID] = terminalSubmission{launchID: rec.Metadata.RuntimeLaunchID, runtimeID: rec.Metadata.RuntimeHandleID, harness: rec.Harness, at: m.clock()}
}

func (m *Manager) lastTerminalSubmissionAt(rec domain.SessionRecord) time.Time {
	m.agentOpMu.Lock()
	defer m.agentOpMu.Unlock()
	if submission, ok := m.terminalSubmissions[rec.ID]; ok && submission.launchID == rec.Metadata.RuntimeLaunchID && submission.runtimeID == rec.Metadata.RuntimeHandleID && submission.harness == rec.Harness {
		return submission.at
	}
	return time.Time{}
}

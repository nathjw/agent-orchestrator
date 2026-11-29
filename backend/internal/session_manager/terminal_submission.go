package sessionmanager

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// BeginTerminalInput persists admission before an external pane write. The
// input lease must remain held until the returned function finishes. If the
// daemon dies before that acknowledgement, completion keeps the obligation.
func (m *Manager) BeginTerminalInput(ctx context.Context, id domain.SessionID) (func() error, error) {
	store, ok := m.store.(interface {
		BeginTaskTerminalInput(context.Context, domain.SessionID, string, string, string, time.Time) error
		FinishTaskTerminalInput(context.Context, string, time.Time) error
	})
	if !ok {
		return func() error { return nil }, nil
	}
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	// Shell/review terminal IDs have their own resource ownership. Only a
	// session's TUI input participates in its task completion evidence.
	if !found || domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeTUI {
		return func() error { return nil }, nil
	}
	receipt := uuid.NewString()
	if err := store.BeginTaskTerminalInput(ctx, id, receipt, rec.Metadata.RuntimeLaunchID, rec.Metadata.RuntimeHandleID, m.clock()); err != nil {
		return nil, err
	}
	return sync.OnceValue(func() error {
		// A disconnected sender must not strand a write that returned. Storage
		// failures still leave the durable obligation for explicit stop/recovery.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return store.FinishTaskTerminalInput(saveCtx, receipt, m.clock())
	}), nil
}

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

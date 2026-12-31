package sessionmanager

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// An invocation can fail before publishing scratch or after inference, never
// both. Keep the unpublished fact outside the worker's scratch and artifacts
// until the scheduler has committed its receipt and reclaimed the directory.
type invocationRecovery struct {
	SessionID     domain.SessionID
	RunID         domain.AutomationRunID
	WorkspacePath string
	Turn          *domain.AutomationTurn
}

func (m *Manager) recoveryPath(run domain.AutomationRunID) string {
	return filepath.Join(m.dataDir, fmt.Sprintf("automation-recovery-%x.json", sha256.Sum256([]byte(run))))
}

func (m *Manager) retainInvocation(pending invocationRecovery) error {
	data, err := json.Marshal(pending)
	if err == nil {
		err = hookutil.AtomicWriteFile(m.recoveryPath(pending.RunID), data, 0600)
	}
	if err != nil {
		// Even if the state directory is unwritable, the live scheduler can
		// still retry this exact result without issuing another provider call.
		m.unwrittenInvocations.Store(pending.RunID, pending)
	}
	return err
}

func (m *Manager) invocationRecovery(id domain.SessionID, run domain.AutomationRunID) (invocationRecovery, error) {
	var pending invocationRecovery
	if value, ok := m.unwrittenInvocations.Load(run); ok {
		pending = value.(invocationRecovery)
	} else {
		path := m.recoveryPath(run)
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			return pending, nil
		}
		if err != nil {
			return pending, err
		}
		if !info.Mode().IsRegular() {
			return pending, domain.ErrSessionChanged
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return pending, err
		}
		if err = json.Unmarshal(data, &pending); err != nil {
			return pending, err
		}
	}
	hasTurn, hasWorkspace := pending.Turn != nil, pending.WorkspacePath != ""
	if pending.SessionID != id || pending.RunID != run || hasTurn == hasWorkspace ||
		pending.Turn != nil && (pending.Turn.ID != run || pending.Turn.SessionID != id) {
		return invocationRecovery{}, domain.ErrSessionChanged
	}
	return pending, nil
}

func (m *Manager) PendingAutomationTurn(ctx context.Context, id domain.SessionID, run domain.AutomationRunID) (*domain.AutomationTurn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pending, err := m.invocationRecovery(id, run)
	return pending.Turn, err
}

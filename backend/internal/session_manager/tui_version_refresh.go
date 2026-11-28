package sessionmanager

import (
	"context"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (m *Manager) terminalVersionRefreshSupported(harness domain.AgentHarness) bool {
	agent, ok := m.agents.Agent(harness)
	if !ok {
		return false
	}
	capability, ok := agent.(ports.AgentTerminalVersionRefresher)
	return ok && capability.SupportsTerminalVersionRefresh()
}

// verifyRefreshedTerminal waits out immediate CLI argument/history failures.
// Seeing the supervisor spawn once is not startup success: its child can still
// exit on invalid resume arguments. Unknown probes fail closed without treating
// the process as dead or deleting its previous release reference.
func (m *Manager) verifyRefreshedTerminal(ctx context.Context, handle ports.RuntimeHandle, id domain.SessionID, launchID string) error {
	alive, err := m.waitForExactLaunch(ctx, handle, id, launchID)
	if err != nil || !alive {
		return errors.Join(ErrNotResumable, err)
	}
	settled := time.NewTimer(time.Second)
	defer settled.Stop()
	ticker := time.NewTicker(launchPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-settled.C:
			alive, err := m.exactLaunchAlive(ctx, handle, id, launchID)
			if err != nil || !alive {
				return errors.Join(ErrNotResumable, err)
			}
			return nil
		case <-ticker.C:
			alive, err := m.exactLaunchAlive(ctx, handle, id, launchID)
			if err != nil || !alive {
				return errors.Join(ErrNotResumable, err)
			}
		}
	}
}

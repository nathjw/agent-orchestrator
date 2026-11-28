package sessionmanager

import (
	"context"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// terminalIdleForRestart proves, with the input gate closed, that restarting
// loses nothing typed. An idle report newer than the last input is proof.
// Input that changed nothing (a focus change when a viewer leaves, the
// terminal's reply to a query) sends no new idle report, so it would keep the
// session on the old release for good. Then the provider's screen, sampled
// once that input settled, must show an idle agent with an empty composer.
func (m *Manager) terminalIdleForRestart(ctx context.Context, rec domain.SessionRecord, lastInputAt time.Time) bool {
	if tuiIdleAfterInput(rec, lastInputAt) {
		return true
	}
	if rec.Activity.State != domain.ActivityIdle || m.clock().Before(lastInputAt.Add(interfaceTransitionIdleSettle)) {
		return false
	}
	agent, ok := m.agents.Agent(rec.Harness)
	if !ok {
		return false
	}
	inspector, ok := agent.(ports.TerminalSurfaceInspector)
	if !ok {
		return false
	}
	styled, ok := m.runtime.(ports.StyledTerminalOutputReader)
	if !ok {
		return false
	}
	handle := runtimeHandle(rec.Metadata)
	for sample := 0; sample < interfaceTransitionSurfaceIdleSamples; sample++ {
		if sample > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(interfaceTransitionPoll):
			}
		}
		output, err := styled.GetStyledOutput(ctx, handle, interfaceTransitionOutputLines)
		if err != nil {
			return false
		}
		observation := inspector.InspectTerminalSurface(output)
		if observation.Work != ports.TerminalSurfaceWorkIdle || observation.Composer != ports.TerminalComposerEmpty {
			return false
		}
	}
	return true
}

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

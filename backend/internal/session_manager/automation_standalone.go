package sessionmanager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
)

type automationTurns interface {
	CaptureAutomationTurn(context.Context, domain.AutomationTurn) error
	GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
}

func (m *Manager) invocationWorkspace() (*scratch.Workspace, error) {
	return scratch.New(scratch.Options{ManagedRoot: filepath.Join(m.dataDir, "automation-workers")})
}

// Only this registered, non-resumable call can produce a turn receipt. Keep
// dispatch admission and the harness reservation until the driver drains.
func (m *Manager) spawnInvocation(ctx context.Context, cfg ports.SpawnConfig, driver ports.AutomationChatDriver, release func()) (domain.SessionRecord, int, int, error) {
	var empty domain.SessionRecord
	store, ok := m.store.(automationTurns)
	if !ok || cfg.AgentAccountID == "" || !m.DispatchGate.Enter() {
		release()
		return empty, 0, 0, ErrAutomationUnavailable
	}
	handedOff := false
	defer func() {
		if !handedOff {
			release()
			m.DispatchGate.Leave()
		}
	}()
	seed := m.automationSeed(cfg)
	seed.ProvisionState = domain.SessionProvisionProvisioning
	rec, fresh, err := m.store.CreateAutomationSession(ctx, seed)
	if err != nil {
		return empty, 0, 0, err
	}
	if !fresh {
		return rec, 0, 0, nil
	}
	turnCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	finish := m.trackChatLaunch(rec.ID, cancel)
	defer func() {
		if !handedOff {
			finish()
		}
	}()
	// Stop can terminate the committed seed and reclaim its workspace before
	// launch registration. Re-read both sides of the reservation now that a
	// concurrent stop must drain us before it can finish cleanup.
	rec, err = m.getRecord(turnCtx, rec.ID)
	if err != nil {
		return empty, 0, 0, err
	}
	run, found, err := store.GetAutomationRun(turnCtx, *cfg.AutomationRunID)
	if err != nil {
		return empty, 0, 0, err
	}
	if !found || run.StopRequested || run.Status != domain.AutomationRunSpawning || run.TurnResult != "" ||
		rec.IsTerminated || !rec.AutomationWorker || rec.ProvisionState != domain.SessionProvisionProvisioning ||
		rec.AutomationRunID == nil || *rec.AutomationRunID != run.ID || rec.ProjectID != run.WorktreeProjectID ||
		run.SessionID != nil && *run.SessionID != rec.ID {
		return empty, 0, 0, domain.ErrSessionChanged
	}
	var path string
	if cfg.AutomationWorktree {
		path, err = m.provisionAutomationWorktree(turnCtx, rec, &cfg)
	} else {
		path, err = m.provisionAutomationScratch(turnCtx, rec, cfg)
	}
	if err != nil {
		return empty, 0, 0, err
	}
	ready, err := m.store.SetSessionProvisionState(turnCtx, rec.ID, domain.SessionProvisionReady, "", m.clock())
	if err != nil || !ready {
		return empty, 0, 0, errors.Join(domain.ErrSessionChanged, err)
	}
	rec, err = m.getRecord(turnCtx, rec.ID)
	if err != nil {
		return empty, 0, 0, err
	}
	if rec.IsTerminated || !rec.AutomationLaunchCompleted || rec.Metadata.WorkspacePath != path {
		return empty, 0, 0, domain.ErrSessionChanged
	}
	handedOff = true
	m.runInBackground(func() {
		defer m.DispatchGate.Leave()
		defer release()
		defer finish()
		turn := domain.AutomationTurn{Brief: cfg.Prompt, ID: *cfg.AutomationRunID, SessionID: rec.ID, StartedAt: m.clock().UTC()}
		answer, err := m.runAutomationWorker(turnCtx, rec, cfg, driver, path)
		turn.FinishedAt = m.clock().UTC()
		switch {
		case turnCtx.Err() != nil || errors.Is(err, context.Canceled):
			turn.Outcome, turn.Error = "cancelled", "Assigned Chat turn interrupted"
		case err != nil:
			turn.Outcome, turn.Error = "failed", "Assigned Chat turn failed"
		case strings.TrimSpace(answer) == "":
			turn.Outcome, turn.Error = "failed", "Assigned Chat turn returned no answer"
		default:
			const maxAnswerBytes = 16 << 10
			turn.Outcome = "completed"
			turn.Truncated = len(answer) > maxAnswerBytes
			turn.Answer = strings.ToValidUTF8(answer[:min(maxAnswerBytes, len(answer))], "")
		}
		captureCtx, done := spawnRollbackContext(turnCtx)
		defer done()
		if err := store.CaptureAutomationTurn(captureCtx, turn); err != nil {
			keepErr := m.retainInvocation(invocationRecovery{RunID: turn.ID, SessionID: rec.ID, Turn: &turn})
			m.logger.Error("capture automation turn", "session", rec.ID, "error", errors.Join(err, keepErr))
		}
	})
	return rec, len(cfg.Prompt), len(automation.WorkerInstructions), nil
}

func (m *Manager) ReclaimAutomation(ctx context.Context, id domain.SessionID, runID domain.AutomationRunID) error {
	store, ok := m.store.(automationTurns)
	if !ok || m.LaunchInFlight(id) {
		return domain.ErrSessionChanged
	}
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return err
	}
	run, found, err := store.GetAutomationRun(ctx, runID)
	if err != nil {
		return err
	}
	if !found || !run.Restricted() || run.SessionID == nil || *run.SessionID != id || run.TurnResult == "" ||
		!rec.IsTerminated || !rec.AutomationWorker || rec.ProjectID != run.WorktreeProjectID || rec.AutomationRunID == nil || *rec.AutomationRunID != runID {
		return domain.ErrSessionChanged
	}
	pending, err := m.invocationRecovery(id, runID)
	if err != nil {
		return err
	}
	path := rec.Metadata.WorkspacePath
	if pending.WorkspacePath != "" {
		if path != "" && path != pending.WorkspacePath {
			return domain.ErrSessionChanged
		}
		path = pending.WorkspacePath
	}
	if run.WorktreeProjectID != "" {
		if pending.WorkspacePath != "" {
			return domain.ErrSessionChanged
		}
		if err := gitworktree.ReclaimAutomation(ctx, m.automationWorktreeBase(), rec, run.Repositories); err != nil {
			return err
		}
		// Keep the run active on a failed facts write. The next pass can
		// safely retry after the private directory has already gone.
		if err := m.recordWorkspaceCleanup(ctx, rec, domain.DispositionRemoved, "", false); err != nil {
			return err
		}
	} else if path != "" {
		workspace, err := m.invocationWorkspace()
		if err != nil {
			return err
		}
		if err := workspace.DestroyInvocation(ctx, ports.WorkspaceInfo{SessionID: id, Path: path}); err != nil {
			return err
		}
	}
	if _, inMemory := m.unwrittenInvocations.LoadAndDelete(runID); pending.RunID != "" && !inMemory {
		if err := os.Remove(m.recoveryPath(runID)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (m *Manager) provisionAutomationScratch(turnCtx context.Context, rec domain.SessionRecord, cfg ports.SpawnConfig) (string, error) {
	workspace, err := m.invocationWorkspace()
	if err != nil {
		return "", err
	}
	ws, err := workspace.CreateInvocation(rec.ID)
	if err != nil {
		return "", err
	}
	// Cancellation must not strand a newly reserved directory without an owner.
	publishCtx, done := spawnRollbackContext(turnCtx)
	persisted, err := m.store.SetSessionProvisionedWorkspace(publishCtx, rec.ID, "", ws.Path, "", m.clock())
	done()
	if err != nil || !persisted {
		rollbackCtx, cancelRollback := spawnRollbackContext(turnCtx)
		defer cancelRollback()
		cleanupErr := workspace.DestroyInvocation(rollbackCtx, ws)
		if cleanupErr != nil {
			keepErr := m.retainInvocation(invocationRecovery{RunID: *cfg.AutomationRunID, SessionID: rec.ID, WorkspacePath: ws.Path})
			return "", errors.Join(domain.ErrSessionChanged, err, cleanupErr, keepErr)
		}
		return "", errors.Join(domain.ErrSessionChanged, err)
	}

	return ws.Path, nil
}

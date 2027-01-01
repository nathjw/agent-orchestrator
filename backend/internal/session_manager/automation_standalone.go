package sessionmanager

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type automationRunReader interface {
	GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
}

func (m *Manager) invocationWorkspace() (*scratch.Workspace, error) {
	return scratch.New(scratch.Options{ManagedRoot: filepath.Join(m.dataDir, "automation-workers")})
}

func (m *Manager) ReclaimAutomation(ctx context.Context, id domain.SessionID, runID domain.AutomationRunID) error {
	store, ok := m.store.(automationRunReader)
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
		!rec.IsTerminated || !rec.AutomationInvocation || rec.ProjectID != run.WorktreeProjectID || rec.AutomationRunID == nil || *rec.AutomationRunID != runID {
		return domain.ErrSessionChanged
	}
	pending, err := m.invocationRecovery(rec, runID)
	if err != nil {
		return err
	}
	return m.reclaimInvocationWorkspace(ctx, rec, run.Repositories, pending)
}

func (m *Manager) reclaimInvocationWorkspace(ctx context.Context, rec domain.SessionRecord, pins []domain.AutomationRepository, pending invocationRecovery) error {
	path := rec.Metadata.WorkspacePath
	if pending.WorkspacePath != "" {
		path = pending.WorkspacePath
	}
	if rec.ProjectID != "" {
		if err := gitworktree.ReclaimAutomation(ctx, m.automationWorktreeBase(), rec, pins); err != nil {
			return err
		}
	} else if path != "" {
		workspace, err := m.invocationWorkspace()
		if err != nil {
			return err
		}
		if err := workspace.DestroyInvocation(ctx, ports.WorkspaceInfo{SessionID: rec.ID, Path: path}); err != nil {
			return err
		}
	}
	if err := m.retireInvocationRecovery(pending); err != nil {
		return err
	}
	// Failed writes retain cleanup ownership for another pass. The adapters
	// verify absence on retry, even after an interrupted removal.
	return m.recordWorkspaceCleanup(ctx, rec, domain.DispositionRemoved, "", false)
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

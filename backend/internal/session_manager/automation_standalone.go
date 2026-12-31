package sessionmanager

import (
	"context"
	"errors"
	"os"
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
	return m.reclaimInvocationWorkspace(ctx, rec, run.Repositories)
}

type invocationCleanupStore interface {
	InvocationCleanup(context.Context, domain.SessionRecord) (domain.AutomationRunID, []domain.AutomationRepository, error)
	FinishInvocationCleanup(context.Context, domain.SessionID, domain.AutomationRunID) error
}

// A removed schedule cannot confer launch authority. Only the cleanup
// sweep may use its reservation identity, on a local copy of the owner.
func (m *Manager) reclaimDetachedInvocation(ctx context.Context, id domain.SessionID) error {
	st, ok := m.store.(invocationCleanupStore)
	if !ok {
		return nil
	}
	if m.LaunchInFlight(id) {
		return domain.ErrSessionChanged
	}
	if err := m.beginAgentOperation(ctx, id, agentOperationKill); err != nil {
		return err
	}
	defer m.endAgentOperation(id, agentOperationKill)
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return err
	}
	if !rec.IsTerminated || !rec.AutomationInvocation || rec.AutomationRunID != nil ||
		rec.Metadata.RuntimeHandleID != "" || rec.Metadata.RuntimeLaunchID != "" {
		return domain.ErrSessionChanged
	}
	runID, pins, err := st.InvocationCleanup(ctx, rec)
	if err != nil || runID == "" {
		return err
	}
	facts, found, err := m.store.GetSessionCleanupFacts(ctx, id)
	if err != nil {
		return err
	}
	if !found || facts.SessionGeneration != rec.CleanupGeneration || facts.WorkspaceDisposition != domain.DispositionRemoved {
		rec.AutomationRunID = &runID
		if err := m.reclaimInvocationWorkspace(ctx, rec, pins); err != nil {
			return err
		}
	}
	return st.FinishInvocationCleanup(ctx, id, runID)
}

func (m *Manager) reclaimInvocationWorkspace(ctx context.Context, rec domain.SessionRecord, pins []domain.AutomationRepository) error {
	id, runID := rec.ID, *rec.AutomationRunID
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
	if rec.ProjectID != "" {
		if pending.WorkspacePath != "" {
			return domain.ErrSessionChanged
		}
		if err := gitworktree.ReclaimAutomation(ctx, m.automationWorktreeBase(), rec, pins); err != nil {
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

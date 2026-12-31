package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
)

func (m *Manager) automationWorktreeBase() string {
	return filepath.Join(m.dataDir, "automation-worktrees")
}

// The session already owns this claim and its launch is registered. A failed
// setup follows the normal stop/receipt/reclaim path, including after restart.
func (m *Manager) provisionAutomationWorktree(ctx context.Context, rec domain.SessionRecord, cfg *ports.SpawnConfig) (*ports.WorkspaceProjectInfo, error) {
	store, ok := m.store.(interface {
		automationClaims
		PinAutomationRepositories(context.Context, domain.AutomationRunID, domain.SessionID, []domain.AutomationRepository, time.Time) error
	})
	if !ok || rec.ProjectID == "" || rec.ProjectID != cfg.ProjectID || !rec.AutomationInvocation || rec.AutomationRunID == nil || *rec.AutomationRunID != *cfg.AutomationRunID || rec.IsTerminated {
		return nil, ErrAutomationUnavailable
	}
	plan, err := gitworktree.PlanAutomation(ctx, m.store, rec.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAutomationUnavailable, err)
	}
	root, err := gitworktree.ReserveAutomation(m.automationWorktreeBase(), rec)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot reserve private checkout directory", ErrAutomationUnavailable)
	}
	path := filepath.Join(root, "checkout")
	runID := *cfg.AutomationRunID
	err = plan.Materialize(ctx, root, func(pins []domain.AutomationRepository) error {
		if err := store.PinAutomationRepositories(ctx, runID, rec.ID, pins, m.clock()); err != nil {
			return errors.New("cannot save repository bases")
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAutomationUnavailable, err)
	}
	// Recheck revocation after the remote I/O and construct the actual brief
	// from the immutable version and the pins committed before checkout.
	run, found, err := store.GetAutomationRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	if !found || run.WorktreeProjectID != rec.ProjectID || !slices.Equal(run.Repositories, plan.Repositories) {
		return nil, domain.ErrSessionChanged
	}
	v, allowed, err := store.GetAutomationDispatch(ctx, runID)
	if err != nil {
		return nil, err
	}
	if !allowed || v.Target != domain.AutomationWorktree || v.ProjectID != rec.ProjectID {
		return nil, domain.ErrSessionChanged
	}
	cfg.Prompt = automation.WorkerConfig(v, run).Prompt
	_, err = m.mutateSession(ctx, rec.ID, func(cur *domain.SessionRecord) (bool, error) {
		if cur.IsTerminated || !cur.AutomationInvocation || cur.AutomationRunID == nil || *cur.AutomationRunID != runID || cur.ProvisionState != domain.SessionProvisionProvisioning || cur.Metadata.WorkspacePath != "" {
			return false, domain.ErrSessionChanged
		}
		cur.Metadata.WorkspacePath = path
		cur.Metadata.Prompt = cfg.Prompt
		cur.UpdatedAt = m.clock()
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	// Describe the already materialized checkout to ordinary Chat. The
	// scheduler owns cleanup, including Git metadata outside the working tree.
	ws := &ports.WorkspaceProjectInfo{Root: ports.WorkspaceInfo{
		Path: path, ProjectID: rec.ProjectID, SessionID: rec.ID, Borrowed: true,
		BaseSHA: run.Repositories[0].SHA, BaseRef: "refs/ao/base",
	}}
	for _, pin := range run.Repositories {
		ws.Worktrees = append(ws.Worktrees, ports.WorkspaceRepoInfo{
			RepoName: pin.Name, RelativePath: pin.RelativePath, Path: filepath.Join(path, pin.RelativePath),
			ProjectID: rec.ProjectID, SessionID: rec.ID, BaseSHA: pin.SHA, BaseRef: "refs/ao/base",
		})
	}
	return ws, nil
}

// Keep setup evidence even if the scheduler restarts before it captures the
// turn. Only checkout diagnostics designed for display may name repositories.
func (m *Manager) recordAutomationSetupFailure(ctx context.Context, id domain.SessionID, cause error) {
	if cause == nil || errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	message := "Scheduled Chat could not start. Check the selected login, model and approval policy."
	switch {
	case errors.Is(cause, ErrAutomationUnavailable):
		message = cause.Error()
	case errors.Is(cause, ErrSpawnAgentAccount):
		message = "The selected agent login or launch environment is unavailable."
	case errors.Is(cause, ErrSpawnPrompt):
		message = "Cannot prepare the scheduled prompt. Check the pinned project rules and reviewed memory source."
	case errors.Is(cause, ErrSpawnArtifactDir):
		message = "Cannot prepare the session artifact directory."
	case errors.Is(cause, domain.ErrSessionChanged):
		message = "Scheduled session ownership or dispatch changed during setup."
	}
	cleanup, cancel := spawnRollbackContext(ctx)
	defer cancel()
	if _, err := m.store.SetSessionProvisionState(cleanup, id, domain.SessionProvisionFailed, message, m.clock()); err != nil {
		m.logger.Warn("save scheduled setup failure", "session", id, "error", err)
	}
}

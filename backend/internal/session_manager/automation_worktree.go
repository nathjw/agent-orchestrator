package sessionmanager

import (
	"context"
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
func (m *Manager) provisionAutomationWorktree(ctx context.Context, rec domain.SessionRecord, cfg *ports.SpawnConfig) (string, error) {
	store, ok := m.store.(interface {
		automationClaims
		PinAutomationRepositories(context.Context, domain.AutomationRunID, domain.SessionID, []domain.AutomationRepository, time.Time) error
	})
	if !ok || rec.ProjectID == "" || rec.ProjectID != cfg.ProjectID || !rec.AutomationInvocation || rec.AutomationRunID == nil || *rec.AutomationRunID != *cfg.AutomationRunID || rec.IsTerminated {
		return "", ErrAutomationUnavailable
	}
	plan, err := gitworktree.PlanAutomation(ctx, m.store, rec.ProjectID)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrAutomationUnavailable, err)
	}
	root, err := gitworktree.ReserveAutomation(m.automationWorktreeBase(), rec)
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, "checkout")
	runID := *cfg.AutomationRunID
	err = plan.Materialize(ctx, root, func(pins []domain.AutomationRepository) error {
		return store.PinAutomationRepositories(ctx, runID, rec.ID, pins, m.clock())
	})
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrAutomationUnavailable, err)
	}
	// Recheck revocation after the remote I/O and construct the actual brief
	// from the immutable version and the pins committed before checkout.
	run, found, err := store.GetAutomationRun(ctx, runID)
	if err != nil {
		return "", err
	}
	if !found || run.WorktreeProjectID != rec.ProjectID || !slices.Equal(run.Repositories, plan.Repositories) {
		return "", domain.ErrSessionChanged
	}
	v, allowed, err := store.GetAutomationDispatch(ctx, runID)
	if err != nil {
		return "", err
	}
	if !allowed || v.Target != domain.AutomationWorktree || v.ProjectID != rec.ProjectID {
		return "", domain.ErrSessionChanged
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
	return path, err
}

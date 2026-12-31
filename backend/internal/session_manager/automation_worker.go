package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
)

var ErrAutomationUnavailable = errors.New("isolated automation worker unavailable")

type automationChat interface {
	AutomationDriver(context.Context, domain.AgentHarness) (ports.AutomationChatDriver, error)
}

type automationClaims interface {
	GetAutomationRun(context.Context, domain.AutomationRunID) (domain.AutomationRun, bool, error)
	GetAutomationDispatch(context.Context, domain.AutomationRunID) (domain.AutomationVersion, bool, error)
}

// Rebuild from the daemon's claim. An exact comparison also rejects new
// ordinary launch options unless deliberately included in the worker policy.
func (m *Manager) automationDriver(ctx context.Context, cfg ports.SpawnConfig) (ports.AutomationChatDriver, error) {
	store, ok := m.store.(automationClaims)
	if !ok || cfg.AutomationRunID == nil || *cfg.AutomationRunID == "" {
		return nil, fmt.Errorf("%w: a scheduler claim is required", ErrAutomationUnavailable)
	}
	run, found, err := store.GetAutomationRun(ctx, *cfg.AutomationRunID)
	if err != nil {
		return nil, err
	}
	if !found || run.Status != domain.AutomationRunSpawning || run.Revision == nil {
		return nil, fmt.Errorf("%w: a versioned spawning occurrence is required", ErrAutomationUnavailable)
	}
	v, allowed, err := store.GetAutomationDispatch(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	if !allowed || !v.AutomationWorker || v.Kind != domain.KindWorker || run.AutomationID != v.AutomationID ||
		*run.Revision != v.Revision || !reflect.DeepEqual(cfg, automation.WorkerConfig(v, run)) {
		return nil, fmt.Errorf("%w: launch does not match the isolated worker claim", ErrAutomationUnavailable)
	}
	if !cfg.Harness.IsKnown() || v.Mode != "" {
		return nil, fmt.Errorf("%w: choose a supported Chat harness without an agent mode override", ErrAutomationUnavailable)
	}
	chat, ok := m.chat.(automationChat)
	if !ok || !filepath.IsAbs(m.dataDir) {
		return nil, fmt.Errorf("%w: host lacks an isolated Chat runtime or private data directory", ErrAutomationUnavailable)
	}
	driver, err := chat.AutomationDriver(ctx, cfg.Harness)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("%w: %w", ErrAutomationUnavailable, err)
	}
	return driver, err
}

// SpawnAutomationWorker deliberately bypasses task setup, agent accounts,
// ordinary worktrees, environment augmentation, MCP, hooks and resumable controllers.
// The input and result pass directly through the one-shot Chat call. No AO
// credential (including a project token) needs to enter the runtime.
func (m *Manager) SpawnAutomationWorker(ctx context.Context, cfg ports.SpawnConfig) (domain.SessionRecord, int, int, error) {
	var empty domain.SessionRecord
	if !m.DispatchGate.Enter() {
		return empty, 0, 0, dispatch.ErrPaused
	}
	defer m.DispatchGate.Leave()
	driver, err := m.automationDriver(ctx, cfg)
	if err != nil {
		return empty, 0, 0, err
	}
	if driver == nil {
		return empty, 0, 0, ErrAutomationUnavailable
	}
	release, err := m.beginHarnessUse(cfg.Harness)
	if err != nil {
		return empty, 0, 0, err
	}
	if cfg.ProjectID == "" || cfg.AutomationWorktree {
		return m.spawnInvocation(ctx, cfg, driver, release)
	}
	defer release()

	base := filepath.Join(m.dataDir, "automation-workers")
	if err := os.MkdirAll(base, 0700); err != nil {
		return empty, 0, 0, err
	}
	root, err := os.MkdirTemp(base, "run-")
	if err != nil {
		return empty, 0, 0, err
	}
	defer os.RemoveAll(root)
	seed := m.automationSeed(cfg)
	rec, fresh, err := m.store.CreateAutomationSession(ctx, seed)

	if err != nil {
		return empty, 0, 0, err
	}
	if !rec.AutomationWorker || rec.AutomationRunID == nil || *rec.AutomationRunID != *cfg.AutomationRunID || rec.UseMemories || rec.AutoReviewEnabled || rec.Mode != domain.SessionModeChat {
		return empty, 0, 0, ErrAutomationUnavailable
	}
	if !fresh {
		if rec.AutomationLaunchCompleted {
			return rec, 0, 0, nil
		}
		return empty, 0, 0, domain.ErrSessionChanged
	}

	// Stay inside the scheduler's spawn lease. Never hand an unaccepted
	// provider result to a normal chat controller or retry with more tools.
	turnCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	finishLaunch := m.trackChatLaunch(rec.ID, cancel)
	defer finishLaunch()
	answer, turnErr := m.runAutomationWorker(turnCtx, rec, cfg, driver, root)
	if turnErr == nil {
		turnErr = turnCtx.Err()
	}
	if turnErr == nil && strings.TrimSpace(answer) == "" {
		turnErr = errors.New("automation worker returned no result")
	}
	rec, err = m.finishAutomationWorker(turnCtx, rec, answer, turnErr == nil)
	return rec, len(cfg.Prompt), len(automation.WorkerInstructions), errors.Join(turnErr, err)
}

func (m *Manager) runAutomationWorker(turnCtx context.Context, rec domain.SessionRecord, cfg ports.SpawnConfig, driver ports.AutomationChatDriver, root string) (string, error) {
	current, err := m.getRecord(turnCtx, rec.ID)
	if err != nil {
		return "", err
	}
	if current.IsTerminated || !current.AutomationWorker || current.AutomationRunID == nil || *current.AutomationRunID != *cfg.AutomationRunID {
		return "", domain.ErrSessionChanged
	}
	// Never adopt a pre-existing directory, including a stale symlink. Keep
	// artifacts outside scratch and out of the model's environment.
	artifacts := m.artifactDir(rec.ID)
	if err := os.MkdirAll(filepath.Dir(artifacts), 0700); err != nil {
		return "", err
	}
	if err := os.Mkdir(artifacts, 0700); err != nil {
		return "", fmt.Errorf("reserve fresh invocation artifacts: %w", err)
	}
	if updated, err := m.store.UpdateSessionArtifactOutput(turnCtx, rec.ID, artifacts, domain.SessionOutputNone); err != nil {
		return "", err
	} else if !updated {
		return "", domain.ErrSessionChanged
	}
	home := root
	if cfg.AutomationWorktree {
		// Never treat checked-out dotfiles as driver settings.
		home = filepath.Join(filepath.Dir(root), "home")
		if err := os.Mkdir(home, 0700); err != nil {
			return "", err
		}
	}
	return driver.GenerateAutomation(turnCtx, ports.ChatStartConfig{
		AutomationAccountID: cfg.AgentAccountID, SessionID: rec.ID, ProviderScopeID: uuid.NewString(), ProviderIDsScoped: true, Ephemeral: true,
		WorkspacePath: root, DataDir: home, Env: map[string]string{"HOME": home, "TMPDIR": home, "USERPROFILE": home, "TEMP": home, "TMP": home},
		SystemPrompt: automation.WorkerInstructions, Model: cfg.AgentConfig.Model, Effort: cfg.AgentConfig.Effort,
		Permissions: ports.PermissionModeDefault, ReadOnly: true, DisableNetwork: true, DisableTools: true,
	}, cfg.Prompt)
}

func (m *Manager) stopAutomationWorker(ctx context.Context, rec domain.SessionRecord) (domain.SessionRecord, error) {
	registered, err := m.cancelChatLaunch(ctx, rec.ID)
	if err != nil {
		return domain.SessionRecord{}, err
	}
	stopped, err := m.finishAutomationWorker(ctx, rec, "", false)
	if err == nil && !registered {
		// The session is visible before trackChatLaunch. Drain any launch
		// registered during the write. A later registration will read the
		// terminated row in runAutomationWorker before calling the driver.
		_, err = m.cancelChatLaunch(ctx, rec.ID)
	}
	return stopped, err
}

func (m *Manager) finishAutomationWorker(ctx context.Context, rec domain.SessionRecord, answer string, completed bool) (domain.SessionRecord, error) {
	// Deleting a schedule clears the run link. Retire the same session even
	// then, but only publish a result for the live, original occurrence.
	cleanupCtx, cancel := spawnRollbackContext(ctx)
	defer cancel()
	result, err := m.mutateSession(cleanupCtx, rec.ID, func(cur *domain.SessionRecord) (bool, error) {
		if !cur.AutomationWorker || cur.ProjectID != rec.ProjectID || !cur.CreatedAt.Equal(rec.CreatedAt) ||
			cur.AutomationRunID != nil && (rec.AutomationRunID == nil || *cur.AutomationRunID != *rec.AutomationRunID) {
			return false, domain.ErrSessionChanged
		}
		if cur.IsTerminated {
			return false, nil
		}
		cur.UpdatedAt = m.clock()
		cur.Activity = domain.Activity{State: domain.ActivityExited, LastActivityAt: cur.UpdatedAt}
		cur.IsTerminated = true
		if completed && cur.AutomationRunID != nil && ctx.Err() == nil {
			cur.Metadata.LatestAssistantUpdate = answer
			cur.Metadata.LatestAssistantUpdateAt = cur.UpdatedAt
			cur.AutomationLaunchCompleted = true
		}
		return true, nil
	})
	if err == nil && completed && !result.AutomationLaunchCompleted {
		err = domain.ErrSessionChanged
	}
	return result, err
}

func (m *Manager) automationSeed(cfg ports.SpawnConfig) domain.SessionRecord {
	seed := seedRecord(cfg, domain.ProjectConfig{}, m.clock())
	seed.AutomationWorker = true
	seed.AutoMergeEnabled = *cfg.AutoMergeOverride
	seed.Metadata.Prompt = cfg.Prompt
	seed.Metadata.Model, seed.Metadata.Effort = cfg.AgentConfig.Model, cfg.AgentConfig.Effort
	return seed
}

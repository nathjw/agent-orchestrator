package sessionmanager

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type taskAgentStore interface {
	SetTaskAgentState(context.Context, domain.SessionID, bool, bool, time.Time) error
	SetTaskAgentStopPending(context.Context, domain.SessionID, bool) error
	SetTaskAgentTerminalOutput(context.Context, domain.SessionID, string, string) error
}

func (m *Manager) taskAgentParent(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	rec, ok, err := m.store.GetSession(ctx, id)
	if err != nil {
		return rec, err
	}
	if !ok {
		return rec, ErrNotFound
	}
	if rec.AutomationInvocation || rec.Kind != domain.KindWorker || rec.TaskParentID != "" || rec.IsTerminated || rec.IsTaskPreparation || rec.ProvisionState.IsProvisioning() || rec.ProvisionState == domain.SessionProvisionFailed {
		return rec, fmt.Errorf("additional agents require an active session with a ready workspace")
	}
	info, err := os.Stat(rec.Metadata.WorkspacePath)
	if err != nil {
		return rec, fmt.Errorf("task checkout unavailable: %w", err)
	}
	if !info.IsDir() {
		return rec, fmt.Errorf("task checkout is not a directory")
	}
	return rec, nil
}

func (m *Manager) taskAgentInputBlocked(id domain.SessionID) bool {
	if m.store == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	return m.taskAgentExecutionAllowed(ctx, id) != nil
}

func (m *Manager) taskAgentExecutionAllowed(ctx context.Context, id domain.SessionID) error {
	if m.store == nil {
		return nil
	}
	reader, ok := m.store.(interface {
		TaskAgentInputBlocked(context.Context, domain.SessionID) (bool, error)
	})
	if !ok {
		return nil
	}
	blocked, err := reader.TaskAgentInputBlocked(ctx, id)
	if err != nil {
		return err
	}
	if blocked {
		return domain.ErrTaskAgentReadOnly
	}
	return nil
}

// ManageTaskAgent owns the existing exclusive session/input fence. Durable
// denial is published before controller shutdown, fencing detached dispatchers.
// A failed stop keeps that denial in place; retry confirms shutdown before any
// unlock/restore is allowed. Neither operation launches or replays a turn.
func (m *Manager) ManageTaskAgent(ctx context.Context, id domain.SessionID, action, name string) (domain.SessionRecord, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), killTeardownBudget)
	defer cancel()
	if err := m.beginAgentOperation(ctx, id, agentOperationTaskAgent); err != nil {
		return domain.SessionRecord{}, err
	}
	defer m.endAgentOperation(id, agentOperationTaskAgent)
	return m.manageTaskAgentLocked(ctx, id, action)
}

// checkTaskMutationUnderAgentLease refuses an existing workflow owner before
// service effects start. Release the short storage lease before I/O: workflow
// preparation must acquire this agent's operation lease before claiming a new
// durable operation. Storage writers still check ownership in their transaction.
func (m *Manager) checkTaskMutationUnderAgentLease(ctx context.Context, id domain.SessionID) error {
	store, ok := m.store.(interface {
		TryAcquireTaskMutation(context.Context, domain.SessionID) (context.Context, func(), error)
	})
	if !ok {
		return nil
	}
	_, release, err := store.TryAcquireTaskMutation(ctx, id)
	if err != nil {
		return err
	}
	release()
	return nil
}

// The caller holds this agent's operation fence through the entire stop.
func (m *Manager) manageTaskAgentLocked(ctx context.Context, id domain.SessionID, action string) (domain.SessionRecord, error) {
	if err := m.checkTaskMutationUnderAgentLease(ctx, id); err != nil {
		return domain.SessionRecord{}, err
	}
	store, ok := m.store.(taskAgentStore)
	if !ok {
		return domain.SessionRecord{}, fmt.Errorf("task agents unavailable")
	}
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return rec, err
	}
	if rec.TaskParentID == "" {
		return rec, fmt.Errorf("session is not an additional task agent")
	}
	if active, err := m.hasActiveInterfaceTransition(ctx, id); err != nil {
		return rec, err
	} else if active {
		return rec, ErrInterfaceTransitionInProgress
	}
	locked, archived := rec.TaskAgentLocked, rec.TaskAgentArchived
	switch action {
	case "lock":
		locked = true
	case "unlock":
		locked = false
	case "archive":
		archived = true
	case "restore":
		archived = false
	default:
		return rec, fmt.Errorf("unknown task agent action %q", action)
	}

	// Even unlock/restore fence intake until the stopped boundary is confirmed.
	if err := store.SetTaskAgentStopPending(ctx, id, true); err != nil {
		return rec, err
	}
	if err := store.SetTaskAgentState(ctx, id, true, rec.TaskAgentArchived || archived, m.clock()); err != nil {
		return rec, err
	}
	if !rec.IsTerminated {
		if err := m.retainTaskAgentTerminal(ctx, rec); err != nil {
			return rec, err
		}
		if err := m.releaseTerminalRuntime(ctx, rec); err != nil {
			return rec, err
		}
		if err := m.stopAgentController(ctx, rec); err != nil {
			return rec, err
		}
	}
	releaseShells, err := m.beginShellTerminalTeardown(ctx, id)
	if err != nil {
		return rec, err
	}
	if releaseShells != nil {
		defer releaseShells()
	}

	if chat, ok := m.chat.(interface {
		CancelTaskAgentWork(context.Context, domain.SessionID) error
	}); ok {
		if err := chat.CancelTaskAgentWork(ctx, id); err != nil {
			return rec, err
		}
	}
	if !rec.IsTerminated && rec.Activity.State != domain.ActivityExited {
		if err := m.recordAgentExited(ctx, rec); err != nil {
			return rec, err
		}
	}
	stopped, err := m.getRecord(ctx, id)
	if err != nil {
		return rec, err
	}
	if !stopped.IsTerminated && stopped.Activity.State != domain.ActivityExited {
		return rec, ErrSwitchSourceStopUnconfirmed
	}
	if err := store.SetTaskAgentState(ctx, id, locked, archived, m.clock()); err != nil {
		return rec, err
	}
	if err := store.SetTaskAgentStopPending(ctx, id, false); err != nil {
		return rec, err
	}
	return m.getRecord(ctx, id)
}

func (m *Manager) retainTaskAgentTerminal(ctx context.Context, rec domain.SessionRecord) error {
	if rec.TaskParentID == "" || domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeTUI || rec.Metadata.RuntimeHandleID == "" {
		return nil
	}
	if rec.Metadata.RuntimeLaunchID != "" && rec.TaskAgentTerminalGeneration == rec.Metadata.RuntimeLaunchID {
		return nil
	}
	out, err := m.runtime.GetOutput(ctx, runtimeHandle(rec.Metadata), 10000)
	if err != nil {
		// An earlier successful stop has retained its screen already. Never treat a
		// failed runtime probe as proof of death or overwrite that screen with empty.
		if rec.TaskAgentTerminalGeneration != "" && rec.TaskAgentTerminalGeneration == rec.Metadata.RuntimeLaunchID {
			return nil
		}
		return fmt.Errorf("preserve terminal history before stopping: %w", err)
	}
	out = rec.TaskAgentTerminalOutput + "\n\n--- Terminal output saved " + m.clock().Format(time.RFC3339) + " ---\n" + out
	if len(out) > 2<<20 {
		out = out[len(out)-(2<<20):]
	}
	if strings.TrimSpace(out) == "" && rec.TaskAgentTerminalOutput != "" {
		return nil
	}
	store, ok := m.store.(taskAgentStore)
	if !ok {
		return fmt.Errorf("terminal history storage unavailable")
	}
	return store.SetTaskAgentTerminalOutput(ctx, rec.ID, out, rec.Metadata.RuntimeLaunchID)
}

func (m *Manager) archiveTaskAgents(ctx context.Context, parent domain.SessionRecord) error {
	if parent.TaskParentID != "" {
		return nil
	}
	recs, err := m.store.ListSessions(ctx, parent.ProjectID)
	if err != nil {
		return err
	}
	for _, rec := range recs {
		if rec.TaskParentID != parent.ID {
			continue
		}
		if _, err := m.ManageTaskAgent(ctx, rec.ID, "archive", ""); err != nil {
			return fmt.Errorf("stop task agent %s before archiving task: %w", rec.ID, err)
		}
	}
	return nil
}

// Parent archival can also arrive from the existing merge lifecycle. Stop its
// extras before workspace cleanup; a failed stop keeps ownership pinned.
func (m *Manager) reconcileTaskAgentStops(ctx context.Context, recs []domain.SessionRecord) {
	parents := make(map[domain.SessionID]domain.SessionRecord, len(recs))
	for _, rec := range recs {
		parents[rec.ID] = rec
	}
	for _, rec := range recs {
		if rec.TaskParentID == "" || rec.TaskOperationID != "" {
			continue
		}
		parent, found := parents[rec.TaskParentID]
		parentArchived := !found || parent.IsTerminated
		needsArchive := parentArchived && !rec.TaskAgentArchived
		needsStop := rec.TaskAgentStopPending || (rec.ExecutionBlocked() && rec.Activity.State != domain.ActivityExited)
		if !needsArchive && !needsStop {
			continue
		}
		if err := m.reconcileTaskAgentStop(ctx, rec, parentArchived); err != nil {
			m.logger.Warn("task agent stop remains pending", "sessionID", rec.ID, "error", err)
		}
	}
}

// taskAgentCoordinationPrompt makes the existing daemon CLI discoverable without
// injecting other agents' transcripts or starting a reactive coordination loop.
func taskAgentCoordinationPrompt(kind domain.SessionKind, id domain.SessionID) string {
	target := "the target worker's task ID"
	if kind == domain.KindWorker {
		target = string(id)
	}
	return "## Additional task agents\n\nTask: " + target + ". Additional agents share live checkout files but have independent conversations; the lead owns workflow and PRs. When asked to coordinate them, read `ao guide task-agents`. Do not assume they inherit this transcript or replace the native reviewer."
}

// A cost-only execution hold requests a reversible process stop. It must never
// manufacture a user archive/lock intent while recovering an interrupted stop.
func (m *Manager) reconcileTaskAgentStop(ctx context.Context, rec domain.SessionRecord, parentArchived bool) error {
	withoutCost := rec
	withoutCost.TaskCostLimitReached = false
	if rec.TaskCostLimitReached && !parentArchived && !withoutCost.ExecutionBlocked() {
		_, err := m.exitAgent(ctx, rec.ID, true)
		return err
	}
	action := "archive"
	if rec.TaskAgentLocked && !parentArchived {
		action = "lock"
	}
	_, err := m.ManageTaskAgent(ctx, rec.ID, action, "")
	return err
}

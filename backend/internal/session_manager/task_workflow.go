package sessionmanager

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
)

// ApplyTaskCommand is the task lifecycle entry point. Runtime, agent and
// cleanup adapters do not decide when a task becomes completed or archived.
func (m *Manager) ApplyTaskCommand(ctx context.Context, request taskworkflow.Request) (domain.TaskWorkflow, error) {
	if m.taskWorkflow == nil {
		return domain.TaskWorkflow{}, errors.New("task workflow storage is unavailable")
	}
	rec, err := m.getRecord(ctx, request.TaskID)
	if err != nil {
		return domain.TaskWorkflow{}, err
	}
	if rec.TaskParentID != "" {
		return domain.TaskWorkflow{}, domain.ErrTaskAgentReadOnly
	}
	// Both workflow Reopen and Resume require explicit recovery authority
	// from the HTTP boundary. A command reason never grants it.
	if request.Command == domain.TaskReopen && rec.WorkQueueHeld &&
		(!rec.WorkQueueCancelled || !taskworkflow.CancelledLeadReopen(ctx, rec.ID)) {
		return domain.TaskWorkflow{}, domain.ErrTaskAgentReadOnly
	}
	if (request.Command == domain.TaskReopen || request.Command == domain.TaskReleaseHold) && (rec.TaskAgentLocked || rec.TaskAgentArchived || rec.TaskAgentStopPending) {
		return domain.TaskWorkflow{}, domain.ErrTaskAgentReadOnly
	}
	task, err := m.taskWorkflow.Run(ctx, request)
	if err == nil && task.CompletedAt != nil && task.Operation == nil {
		f := workflow.CompletionEvidence(task, workflow.Check{})
		if f.Name == "ao.taskCompleted" {
			shadow.Compare(f, "settled", f.Check)
		}
	}
	return task, err
}

// ResumeTaskOperation retries recorded intent with fresh runtime admission.
func (m *Manager) ResumeTaskOperation(ctx context.Context, id string) (domain.TaskWorkflow, error) {
	if m.taskWorkflow == nil {
		return domain.TaskWorkflow{}, errors.New("task workflow storage is unavailable")
	}
	return m.taskWorkflow.Resume(ctx, id)
}

type taskWorkflowEffects struct{ m *Manager }

func (e taskWorkflowEffects) Prepare(ctx context.Context, task domain.TaskWorkflow, command domain.TaskCommand) (func(), error) {
	m := e.m
	transition, err := domain.PlanTaskTransition(task, command)
	if err != nil {
		return nil, err
	}
	// All members use the same Docker endpoint and project policy. Probe once
	// before taking local leases or durable ownership. Recovery must continue
	// the recorded stop, even when the endpoint is currently unavailable.
	if task.Operation == nil && transition.RequireStopped {
		if resources, ok := m.lcm.(interface {
			CheckTaskContainers(context.Context, domain.SessionID) error
		}); ok {
			if err := resources.CheckTaskContainers(ctx, task.TaskID); err != nil {
				return nil, err
			}
		}
	}
	admit := func(id domain.SessionID, kind agentOperationKind) error {
		if command == domain.TaskHold && task.Operation == nil {
			rec, err := m.getRecord(ctx, id)
			if err != nil {
				return err
			}
			m.asyncChatSpawnsMu.Lock()
			starting := m.asyncChatSpawns[id] != nil
			m.asyncChatSpawnsMu.Unlock()
			if starting || rec.ProvisionState.IsProvisioning() {
				return domain.ErrTaskUnsettled
			}
			// Reject busy startup without cancelling it before durable admission.
			// Its rollback would otherwise invalidate the caller's task revision.
			err = m.beginAgentOperation(ctx, id, kind)
			if errors.Is(err, errAgentOperationInProgress) {
				return domain.ErrTaskUnsettled
			}
			return err
		}
		return m.waitTaskAgentOperation(ctx, id, kind, command == domain.TaskStopAndArchive && task.Operation == nil)
	}
	// This closes pane input before draining leases. Physical task mutation locks
	// are acquired only by the individual storage transactions below the engine.
	if err := admit(task.TaskID, agentOperationKill); err != nil {
		return nil, err
	}
	releases := []func(){func() { m.endAgentOperation(task.TaskID, agentOperationKill) }}
	release := func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}
	fail := func(err error) (func(), error) { release(); return nil, err }
	parent, err := m.getRecord(ctx, task.TaskID)
	if err != nil {
		return fail(err)
	}
	if parent.TaskParentID != "" {
		return fail(errors.New("workflow owner must be the root task"))
	}
	if !transition.RequireStopped {
		return release, nil
	}
	if task.Operation == nil && command == domain.TaskComplete && task.Lifecycle == domain.TaskOpen {
		end, err := m.fenceQuiescentTask(ctx, parent, parent.ProjectID)
		if err != nil {
			return fail(err)
		}
		releases = append(releases, end)
		return release, nil
	}
	// Reconstruct admission on recovery without inferring that an idle or missing
	// runtime is stopped. StopMember must still settle each reserved generation.
	rows, err := m.store.ListSessions(ctx, parent.ProjectID)
	if err != nil {
		return fail(err)
	}
	var members []domain.SessionRecord
	for _, row := range rows {
		if row.TaskParentID == parent.ID {
			members = append(members, row)
		}
	}
	sort.Slice(members, func(i, j int) bool { return members[i].ID < members[j].ID })
	for _, member := range members {
		id := member.ID
		if err := admit(id, agentOperationTaskAgent); err != nil {
			return fail(err)
		}
		releases = append(releases, func() { m.endAgentOperation(id, agentOperationTaskAgent) })
	}
	for _, member := range append([]domain.SessionRecord{parent}, members...) {
		if domain.NormalizeSessionMode(member.Mode) == domain.SessionModeChat && m.chat != nil {
			if fencer, ok := m.chat.(interface {
				FenceTaskStop(context.Context, domain.SessionID) (func(), error)
			}); ok {
				end, err := fencer.FenceTaskStop(ctx, member.ID)
				if err != nil {
					return fail(err)
				}
				releases = append(releases, end)
			} else {
				return fail(errors.New("chat task stop admission is unavailable"))
			}
		}
		if active, err := m.hasActiveInterfaceTransition(ctx, member.ID); err != nil {
			return fail(err)
		} else if active {
			return fail(ErrInterfaceTransitionInProgress)
		}
	}
	return release, nil
}

func (e taskWorkflowEffects) StopMember(ctx context.Context, _ domain.TaskOperation, member domain.TaskStoppedMember) error {
	return e.stopMember(ctx, member, e.m.terminateReviewer, true)
}

func (e taskWorkflowEffects) stopMember(ctx context.Context, member domain.TaskStoppedMember, stopReviewer func(context.Context, domain.SessionID, string) error, retainTerminal bool) error {
	m := e.m
	rec, err := m.getRecord(ctx, member.SessionID)
	if err != nil {
		return err
	}
	if rec.Metadata.RuntimeLaunchID != member.RuntimeLaunchID || rec.Metadata.ControllerGeneration != member.ControllerGeneration {
		return domain.ErrTaskChanged
	}
	if err := m.terminateNativeSession(ctx, rec); err != nil {
		return err
	}
	if err := m.importAttachments(ctx, rec); err != nil {
		return err
	}
	endShells, err := m.beginShellTerminalTeardown(ctx, rec.ID)
	if err != nil {
		return err
	}
	if endShells != nil {
		defer endShells()
	}
	if err := stopReviewer(ctx, rec.ID, "task lifecycle stopped execution"); err != nil {
		return err
	}
	if domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat {
		if m.chat == nil {
			return ErrIncompleteHandle
		}
		stopper, ok := m.chat.(interface {
			StopTaskChat(context.Context, domain.SessionID) error
		})
		if !ok {
			return errors.New("confirmed task Chat stop is unavailable")
		}
		if err := stopper.StopTaskChat(ctx, rec.ID); err != nil {
			return err
		}
	} else if rec.Metadata.RuntimeHandleID != "" {
		// Obsolete sessions have no scrollback consumer. The runtime may
		// already be absent, but destruction still has to confirm shutdown.
		if retainTerminal && !rec.IsTerminated {
			if err := m.retainTaskAgentTerminal(ctx, rec); err != nil {
				return err
			}
		}
		if err := m.releaseTerminalRuntime(ctx, rec); err != nil {
			return err
		}
		if err := m.destroySessionRuntime(ctx, runtimeHandle(rec.Metadata)); err != nil {
			return err
		}
	} else if member.RuntimeLaunchID != "" || rec.Activity.State != domain.ActivityExited {
		return ErrIncompleteHandle
	}
	if chat, ok := m.chat.(interface {
		CancelTaskAgentWork(context.Context, domain.SessionID) error
	}); ok {
		if err := chat.CancelTaskAgentWork(ctx, rec.ID); err != nil {
			return err
		}
	}
	if resources, ok := m.lcm.(interface {
		ConfirmTaskContainersStopped(context.Context, domain.SessionID) error
	}); ok {
		if err := resources.ConfirmTaskContainersStopped(ctx, rec.ID); err != nil {
			return err
		}
	}
	if m.lcm != nil && rec.TaskLifecycle != domain.TaskArchived {
		if err := m.recordAgentExited(ctx, rec); err != nil {
			return err
		}
	}
	// Persist only the confirmed generation's exit. Task lifecycle remains open
	// until all receipts and remaining work pass the atomic commit validation.
	stopped, err := m.mutateSession(ctx, rec.ID, func(current *domain.SessionRecord) (bool, error) {
		if current.Metadata.RuntimeLaunchID != member.RuntimeLaunchID || current.Metadata.ControllerGeneration != member.ControllerGeneration {
			return false, domain.ErrTaskChanged
		}
		if current.Activity.State == domain.ActivityExited && !current.TaskAgentStopPending {
			return false, nil
		}
		current.Activity = domain.Activity{State: domain.ActivityExited, LastActivityAt: m.clock()}
		// Keep the exact terminal handle until the stop receipt commits. A
		// crash after this write must still permit an idempotent stop retry.
		return true, nil
	})
	if err != nil {
		return err
	}
	m.finalizeStoppedUsage(ctx, stopped)
	if rec.TaskParentID != "" {
		if store, ok := m.store.(taskAgentStore); ok {
			return store.SetTaskAgentStopPending(ctx, rec.ID, false)
		}
	}
	return nil
}

func (m *Manager) taskState(ctx context.Context, id domain.SessionID) (domain.TaskWorkflow, error) {
	store, ok := m.store.(taskworkflow.Store)
	if !ok {
		return domain.TaskWorkflow{}, errors.New("task workflow storage is unavailable")
	}
	task, found, err := store.GetTaskWorkflow(ctx, id)
	if err != nil {
		return task, err
	}
	if !found {
		return task, ErrNotFound
	}
	return task, nil
}

// RestoreWithMode reveals a worker task without starting its agents. Project
// orchestrator history retains its dedicated provider restoration workflow.
func (m *Manager) RestoreWithMode(ctx context.Context, id domain.SessionID) (RestoreResult, error) {
	rec, found, err := m.store.GetSession(ctx, id)
	if err != nil {
		return RestoreResult{}, err
	}
	if !found {
		return RestoreResult{}, ErrNotFound
	}
	if m.taskWorkflow == nil || rec.Kind == domain.KindOrchestrator {
		return m.restoreExecutionWithMode(ctx, id)
	}
	if rec.TaskParentID != "" {
		return RestoreResult{}, domain.ErrTaskAgentReadOnly
	}
	task, err := m.taskState(ctx, id)
	if err != nil {
		return RestoreResult{}, err
	}
	if task.Lifecycle == domain.TaskArchived {
		if _, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: id, RequestID: uuid.NewString(), Command: domain.TaskRestore, ExpectedRevision: task.Revision}); err != nil {
			return RestoreResult{}, err
		}
	}
	current, err := m.getRecord(ctx, id)
	return RestoreResult{Session: current, Mode: RestoreModeRevealed}, err
}

// ReopenTaskForResume is called by the explicit Resume action, before acquiring
// runtime locks. Background hibernation wake-ups do not call this method.
func (m *Manager) ReopenTaskForResume(ctx context.Context, id domain.SessionID) error {
	if m.taskWorkflow == nil {
		return nil
	}
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return err
	}
	if rec.Kind == domain.KindOrchestrator {
		return nil
	}
	recoverLead := rec.WorkQueueCancelled && taskworkflow.CancelledLeadReopen(ctx, id)
	if rec.TaskAgentLocked || rec.TaskAgentArchived || rec.TaskAgentStopPending || rec.WorkQueueHeld && !recoverLead {
		return domain.ErrTaskAgentReadOnly
	}
	task, err := m.taskState(ctx, id)
	if err != nil {
		return err
	}
	switch task.Lifecycle {
	case domain.TaskOpen:
		if task.Operation != nil {
			return domain.ErrTaskOperationActive
		}
		if !recoverLead {
			return nil
		}
		// An open task can still have a cancelled assignment. Use the same
		// revision-checked operation without starting another delivery epoch.
		fallthrough
	case domain.TaskCompleted:
		_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: task.TaskID, RequestID: uuid.NewString(), Command: domain.TaskReopen, Reason: "explicit_resume", ExpectedRevision: task.Revision})
		return err
	}
	return domain.ErrTaskExecutionClosed
}

// ArchiveCompletedDelivery is the automatic merge policy entry point. A merge
// is a candidate, never authorization to cancel admitted work or ignore epochs.
func (m *Manager) ArchiveCompletedDelivery(ctx context.Context, id domain.SessionID) (bool, error) {
	// This runs in the serial SCM poll. Bound lookup, runner admission, local
	// intake drains and stop effects together, including child-to-root routing.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return false, err
	}
	if rec.TaskParentID != "" {
		rec, err = m.getRecord(ctx, rec.TaskParentID)
		if err != nil {
			return false, err
		}
		if !rec.TerminateOnPRMerge {
			return false, nil
		}
	}
	if rec.Kind != domain.KindWorker {
		return m.Kill(ctx, rec.ID)
	}
	task, err := m.taskState(ctx, rec.ID)
	if err != nil {
		return false, err
	}
	if (rec.TaskType.WithDefault() == domain.TaskImplementation || rec.WorkflowRef != "") && (!rec.TerminateOnPRMerge || task.Lifecycle != domain.TaskCompleted || task.CompletionReason != "prs_settled") {
		return false, nil
	}
	if task.Lifecycle == domain.TaskArchived || task.Lifecycle == domain.TaskOnHold {
		return false, nil
	}
	if task.Lifecycle == domain.TaskOpen {
		task, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: rec.ID, RequestID: uuid.NewString(), Command: domain.TaskComplete, Reason: "prs_settled", ExpectedRevision: task.Revision})
		if err != nil {
			return false, err
		}
	}
	result, err := m.commitTaskArchive(ctx, rec, true, domain.TaskArchive, task.Revision)
	return result.Freed, err
}

func (m *Manager) archiveTask(ctx context.Context, rec domain.SessionRecord, background bool, completedProjectID domain.ProjectID) (KillResult, error) {
	task, err := m.taskState(ctx, rec.ID)
	if err != nil {
		return KillResult{}, err
	}
	if completedProjectID == "" && task.Lifecycle != domain.TaskCompleted && task.Operation == nil {
		if err := m.cancelTaskProvisioning(ctx, rec); err != nil {
			return KillResult{}, err
		}
		// Cancellation can publish rollback/workspace facts. Bind the command to
		// that settled revision, rather than the row captured before setup drained.
		task, err = m.taskState(ctx, rec.ID)
		if err != nil {
			return KillResult{}, err
		}
	}
	command := domain.TaskStopAndArchive
	if completedProjectID != "" {
		if rec.ProjectID != completedProjectID || task.Lifecycle != domain.TaskCompleted {
			return KillResult{}, ErrTaskNotSafelyCompleted
		}
		command = domain.TaskArchive
	} else if task.Lifecycle == domain.TaskCompleted {
		command = domain.TaskArchive
	}
	return m.commitTaskArchive(ctx, rec, background, command, task.Revision)
}

func (m *Manager) commitTaskArchive(ctx context.Context, rec domain.SessionRecord, background bool, command domain.TaskCommand, revision int64) (KillResult, error) {
	// Cleanup starts only after the lifecycle commit and uses its own generation.
	if _, err := m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: rec.ID, RequestID: uuid.NewString(), Command: command, ExpectedRevision: revision}); err != nil {
		return KillResult{}, err
	}
	current, err := m.getRecord(ctx, rec.ID)
	if err != nil {
		return KillResult{}, err
	}
	rec = current
	if rec.Metadata.WorkspacePath == "" {
		return KillResult{}, m.recordWorkspaceCleanup(ctx, rec, domain.DispositionNotApplicable, "", false)
	}
	if err := m.recordWorkspaceCleanup(ctx, rec, domain.DispositionPending, "", false); err != nil {
		return KillResult{}, err
	}
	cleanup := func() (bool, error) {
		reclaim, refusal := m.cleanupWorkspaceUnderGate(m.backgroundContext, rec, workspaceInfo(rec))
		if refusal.refused() {
			return false, &CleanupRefusedError{Code: refusal.code, Reason: refusal.reason}
		}
		finisher, ok := m.store.(interface {
			FinalizeTaskWorkspaceCleanup(context.Context, domain.SessionID, int64) (bool, error)
		})
		if !ok {
			return false, errors.New("generation-scoped task cleanup unavailable")
		}
		if _, err := finisher.FinalizeTaskWorkspaceCleanup(m.backgroundContext, rec.ID, rec.CleanupGeneration); err != nil {
			return false, err
		}
		// Prompt directories are reused by a resumed generation; leave their
		// ordinary final deletion to the task-history deletion workflow.
		return reclaim != ports.WorkspaceReclaimAlreadyAbsent, nil
	}
	if background {
		m.runInBackground(func() {
			if _, err := cleanup(); err != nil {
				m.logger.Warn("archived task workspace retained", "sessionID", rec.ID, "error", err)
			}
		})
		return KillResult{CleanupPending: true}, nil
	}
	freed, err := cleanup()
	return KillResult{Freed: freed}, err
}

// ResumeTaskWithMode is the human resume boundary. Automatic controller wakes
// use ResumeAgentWithMode and cannot reopen a completed task.
func (m *Manager) ResumeTaskWithMode(ctx context.Context, id domain.SessionID) (RestoreResult, error) {
	if err := m.ReopenTaskForResume(ctx, id); err != nil {
		return RestoreResult{}, err
	}
	return m.resumeTaskExecution(ctx, id, nil)
}

// ResumeOpenTaskWithMode resumes only the reviewed open task. In particular,
// it never calls ReopenTaskForResume, even for a cancelled queue lead.
func (m *Manager) ResumeOpenTaskWithMode(ctx context.Context, id domain.SessionID, revision int64) (RestoreResult, error) {
	return m.resumeTaskExecution(ctx, id, &revision)
}

// checkOpenResume runs under the same agent lease that excludes lifecycle
// changes during launch, including when a missing workspace must be restored.
func (m *Manager) checkOpenResume(ctx context.Context, rec domain.SessionRecord, expected *int64) error {
	if expected == nil {
		return nil
	}
	task, err := m.taskState(ctx, rec.ID)
	if err != nil {
		return err
	}
	if task.TaskID != rec.ID || task.Revision != *expected || task.Lifecycle != domain.TaskOpen || task.Operation != nil ||
		rec.Kind != domain.KindWorker || rec.TaskParentID != "" || rec.IsTerminated || rec.WorkQueueCancelled || rec.ExecutionBlocked() {
		return domain.ErrTaskChanged
	}
	return nil
}

func (m *Manager) resumeTaskExecution(ctx context.Context, id domain.SessionID, expected *int64) (RestoreResult, error) {
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return RestoreResult{}, err
	}
	// Reject stale reviews before even inspecting or recreating the workspace.
	// The launch paths repeat this check after acquiring the agent lease.
	if err := m.checkOpenResume(ctx, rec, expected); err != nil {
		return RestoreResult{}, err
	}
	if m.taskWorkflow != nil && rec.Kind == domain.KindWorker && rec.Metadata.WorkspacePath != "" {
		missing, err := workspacePathMissing(rec.Metadata.WorkspacePath)
		if err != nil {
			return RestoreResult{}, err
		}
		if missing {
			return m.restoreExecutionForRevision(ctx, id, expected)
		}
	}
	return m.resumeAgentWithMode(ctx, id, expected)
}

// CompleteSettledTasks evaluates delivery evidence through the same command as
// explicit acceptance. Busy and uncertain candidates remain open for a later
// pass; completion is never inferred from a PR display label.
func (m *Manager) CompleteSettledTasks(ctx context.Context) error {
	if m.taskWorkflow == nil {
		return nil
	}
	reader, ok := m.store.(interface {
		ListTaskCompletionCandidates(context.Context) ([]domain.SessionID, error)
	})
	if !ok {
		return nil
	}
	ids, err := reader.ListTaskCompletionCandidates(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		task, err := m.taskState(ctx, id)
		if err != nil {
			return err
		}
		if task.WorkflowRef != "" || task.Lifecycle != domain.TaskOpen || task.Operation != nil {
			continue
		}
		commandCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err = m.ApplyTaskCommand(commandCtx, taskworkflow.Request{TaskID: id, RequestID: uuid.NewString(), Command: domain.TaskComplete, Reason: "prs_settled", ExpectedRevision: task.Revision})
		cancel()
		if err != nil && !errors.Is(err, ErrTaskNotSafelyCompleted) && !errors.Is(err, domain.ErrTaskUnsettled) && !errors.Is(err, domain.ErrTaskChanged) && !errors.Is(err, domain.ErrTaskOperationActive) && !errors.Is(err, errAgentOperationInProgress) {
			m.logger.Warn("task completion remains unconfirmed", "sessionID", id, "error", err)
		}
	}
	return nil
}

// Task commands wait outside storage and service locks for a previously
// admitted local operation. The engine revalidates the aggregate revision when
// it claims durable ownership, so waiting never authorizes a stale transition.
func (m *Manager) waitTaskAgentOperation(ctx context.Context, id domain.SessionID, kind agentOperationKind, cancelProvisioning bool) error {
	for {
		// Provisioning has its own durable progress/rollback. Drain it before the
		// task operation claims storage, or its rollback writes could wait on us.
		if cancelProvisioning {
			if err := m.cancelAsyncChatSpawn(ctx, id); err != nil {
				return err
			}
		}
		err := m.beginAgentOperation(ctx, id, kind)
		if !errors.Is(err, errAgentOperationInProgress) {
			return err
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// ArchiveReviewedTarget retains completed review tasks until confirmed merge.
// Completion admission fences idle agents; active work is never cancelled here.
// Keep the workspace and transcript intact; automatic review archival performs
// no checkout cleanup and never reopens a completed or archived task.
func (m *Manager) ArchiveReviewedTarget(ctx context.Context, id domain.SessionID) error {
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return err
	}
	if rec.TaskType != domain.TaskPRReview || rec.TaskParentID != "" || rec.TaskAgentLocked || rec.TaskAgentStopPending || rec.WorkQueueHeld || rec.TaskCostLimitReached {
		return domain.ErrTaskUnsettled
	}
	task, err := m.taskState(ctx, id)
	if err != nil {
		return err
	}
	if task.Lifecycle == domain.TaskArchived {
		return nil
	}
	if task.Operation != nil {
		return domain.ErrTaskOperationActive
	}
	if !task.ReviewAutoArchiveOnMerge || task.ReviewTarget == nil || !task.ReviewTarget.PR.Merged || !task.ReviewDelivered() {
		return nil
	}
	if task.Lifecycle == domain.TaskOpen {
		task, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: id, RequestID: uuid.NewString(), Command: domain.TaskComplete, Reason: "review_merged", ExpectedRevision: task.Revision})
		if errors.Is(err, ErrTaskNotSafelyCompleted) {
			return domain.ErrTaskUnsettled
		}
		if err != nil {
			return err
		}
	}
	_, err = m.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: id, RequestID: uuid.NewString(), Command: domain.TaskArchive, Reason: "review_merged", ExpectedRevision: task.Revision})
	return err
}

// StopObsoleteWorkflowSession uses the normal confirmed shutdown boundary
// without archiving the checkout or invoking cleanup or delivery.
func (m *Manager) StopObsoleteWorkflowSession(ctx context.Context, id domain.SessionID, stopReviewer func(context.Context, domain.SessionID, string) error) error {
	rec, err := m.getRecord(ctx, id)
	if err != nil {
		return err
	}
	return (taskWorkflowEffects{m}).stopMember(ctx, domain.TaskStoppedMember{SessionID: id, RuntimeLaunchID: rec.Metadata.RuntimeLaunchID, ControllerGeneration: rec.Metadata.ControllerGeneration}, stopReviewer, false)
}

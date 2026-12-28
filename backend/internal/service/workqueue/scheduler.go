package workqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

const (
	runtimeRetryLimit     = 3
	interruptedRootPrefix = manualInterventionPrefix + "task request interrupted."
	stopFailureDetail     = "\nStop failed: "
)

func budgetBlocked(ctx context.Context, store any, id string) (bool, error) {
	reader, ok := store.(interface {
		QueueBudgetBlocked(context.Context, string) (bool, error)
	})
	if !ok {
		return false, nil
	}
	return reader.QueueBudgetBlocked(ctx, id)
}

// SetRunning saves user intent before any asynchronous process operation.
// Stop remains authoritative even when a second client has a stale revision.
func (s *Service) SetRunning(ctx context.Context, project domain.ProjectID, revision int64, running bool) (domain.ProjectWorkQueue, error) {
	if _, err := s.project(ctx, project, true); err != nil {
		return domain.ProjectWorkQueue{}, err
	}
	q, err := s.d.Store.SetWorkQueueRunning(ctx, project, revision, running, "ready", s.d.Now().UTC())
	s.WakeProject(project)
	return q, changed(err)
}

// Cancel retains history and stops descendants before releasing their lane.
func (s *Service) Cancel(ctx context.Context, project domain.ProjectID, id string, revision int64) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	i, err := s.Item(ctx, project, id)
	if err != nil {
		return err
	}
	if i.State == "completed" && i.Revision == revision {
		err := s.d.Store.CancelCompletedWorkQueueFollowup(ctx, i, s.d.Now().UTC())
		s.WakeProject(project)
		return changed(err)
	}
	if i.State != "in_progress" || i.Revision != revision {
		return changed(domain.ErrWorkQueueConflict)
	}
	i.CancelRequested = true
	i.RuntimeFailures = 0
	i.Phase = "stopping"
	i.UpdatedAt = s.d.Now().UTC()
	err = s.d.Store.UpdateWorkQueueItem(ctx, i)
	s.WakeProject(project)
	return changed(err)
}

// Retry clears a pending error; admitted work keeps its identity and workspace.
func (s *Service) Retry(ctx context.Context, project domain.ProjectID, id string, revision int64) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	i, err := s.Item(ctx, project, id)
	if err != nil {
		return err
	}
	if i.Revision != revision || i.State == "completed" {
		return changed(domain.ErrWorkQueueConflict)
	}
	if i.State == "pending" {
		if i.Settings.TaskType.WithDefault() == domain.TaskImplementation && i.Settings.WorkflowRef == "" {
			return apierr.Conflict("WORK_QUEUE_APPROVAL_REQUIRED", "Review the workflow settings and save this item before starting.", nil)
		}
		// Retry the approved graph. Re-editing here would resolve a new
		// snapshot with the current project settings and discard consent.
		if i.Settings.WorkflowRef != "" {
			if err := s.d.Store.CheckWorkflowStart(ctx, i); err != nil {
				return invalid(err)
			}
		}
		i.Error, i.UpdatedAt = "", s.d.Now().UTC()
		returnErr := s.d.Store.UpdateWorkQueueItem(ctx, i)
		s.WakeProject(project)
		return changed(returnErr)
	}
	if i.Phase == "stopping" || i.CancelRequested && i.Phase == "blocked" {
		// Human recovery retries cleanup, including when no lead was discovered.
		// A prior workflow fence survives; only cleanup's own diagnostic is reset.
		reason, _, stopDiagnostic := strings.Cut(i.Error, stopFailureDetail)
		i.Error = ""
		if strings.HasPrefix(reason, manualInterventionPrefix) &&
			(stopDiagnostic || !strings.HasPrefix(reason, manualInterventionPrefix+"shutdown operation failed after three attempts. ")) {
			i.Error = reason
		}
		i.Phase = "stopping"
		i.Attempt = s.d.NewID()
		i.RuntimeFailures = 0
		_, err := s.save(ctx, i)
		s.WakeProject(project)
		return changed(err)
	}
	if i.Settings.UnboundImplementation() {
		return apierr.Conflict("WORK_QUEUE_APPROVAL_REQUIRED", "Inspect the original task and reconcile its workflow before retrying.", nil)
	}
	if i.ObsoleteAgents || i.Phase != "blocked" {
		return changed(domain.ErrWorkQueueConflict)
	}
	if uncertain, err := s.d.Store.UncertainWorkQueueInput(ctx, i.ID); err != nil {
		return err
	} else if uncertain != "" {
		return apierr.Conflict("WORK_QUEUE_DELIVERY_UNKNOWN", "Cancel this item and verify its uncertain request receipt before requesting more work.", nil)
	}
	if i.LeadSessionID == "" {
		return apierr.Conflict("WORK_QUEUE_REPLACEMENT_REQUIRED", "Cancel this item and add a new work item to retry its saved launch.", nil)
	}
	s.mergeMu.Lock()
	delete(s.mergeAfter, i.ID)
	s.mergeMu.Unlock()
	i.Attempt = s.d.NewID()
	i.ResumeGeneration = 0
	i.RuntimeFailures = 0
	i.Phase = "paused"
	i.Error = ""
	i.UpdatedAt = s.d.Now().UTC()
	err = s.d.Store.UpdateWorkQueueItem(ctx, i)
	s.WakeProject(project)
	return changed(err)
}

// Launch explicitly reconciles a saved launch for its owning project orchestrator.
// Ordinary queue admission launches directly from reconcileItem.
func (s *Service) Launch(ctx context.Context, id, attempt string, caller domain.SessionID) (domain.WorkQueueItem, error) {
	if !s.DispatchGate.Enter() {
		return domain.WorkQueueItem{}, dispatch.ErrPaused
	}
	defer s.DispatchGate.Leave()
	i, err := s.Item(ctx, "", id)
	if err != nil {
		return i, err
	}
	q, ok, err := s.d.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil {
		return i, err
	}
	if !ok || i.ObsoleteAgents || !q.Running || i.CancelRequested || i.Attempt != attempt || i.OrchestratorID != caller || caller == "" {
		return i, apierr.Conflict("WORK_QUEUE_LAUNCH_FENCED", "This startup is no longer active. Do not spawn a replacement lead.", nil)
	}
	if i.Phase != "starting" && i.Phase != "running" {
		return i, apierr.Conflict("WORK_QUEUE_LAUNCH_FENCED", "This work item cannot be started", nil)
	}
	if held, err := budgetBlocked(ctx, s.d.Store, i.ID); err != nil {
		return i, err
	} else if held {
		return i, apierr.Conflict("WORK_QUEUE_BUDGET_HELD", "Resolve the budget hold before starting this assignment", nil)
	}
	work, err := s.d.Runtime.Launch(ctx, i)
	if err != nil {
		return i, err
	}
	if work.TargetSessionID != "" && (work.Phase == "running" || work.Phase == "finished") {
		for range 3 {
			current, err := s.Item(ctx, i.ProjectID, id)
			if err != nil {
				return current, err
			}
			if current.State == "completed" || current.Attempt != attempt {
				break
			}
			current.LeadSessionID = work.TargetSessionID
			queue, _, err := s.d.Store.GetWorkQueue(ctx, current.ProjectID)
			if err != nil {
				return current, err
			}
			if queue.Running && !current.CancelRequested && current.Phase == "starting" {
				if work.Phase == "finished" && work.Outcome != "completed" {
					current.Phase = "blocked"
					current.Error = "Task startup failed: " + work.ErrorMessage
				} else {
					current.Phase = "running"
					current.DispatchAccepted = true
				}
			}
			_, err = s.save(ctx, current)
			if err == nil {
				break
			}
			if !errors.Is(err, domain.ErrWorkQueueConflict) {
				return current, err
			}
		}
	}
	s.WakeProject(i.ProjectID)
	return s.Item(ctx, i.ProjectID, id)
}

// HoldWork defers queue-owned callbacks and interrupted outcomes while paused.
func (s *Service) HoldWork(ctx context.Context, w domain.CoordinationWork) (bool, error) {
	if project, notice := domain.WorkQueueStateNoticeProject(w); notice {
		if w.Phase == "running" || w.Phase == "finished" {
			return false, nil
		}
		current, found, err := s.d.Store.GetWorkQueueStateNotice(ctx, project)
		return !found || !matchesStateNotice(w, current), err
	}
	st, ok := s.d.Store.(interface {
		WorkQueueItemForRequest(context.Context, string) (domain.WorkQueueItem, bool, error)
	})
	if !ok {
		return false, nil
	}
	i, found, err := st.WorkQueueItemForRequest(ctx, w.ID)
	if err != nil || !found {
		return false, err
	}
	if held, err := budgetBlocked(ctx, s.d.Store, i.ID); err != nil || held {
		return true, err
	}
	// Previously reserved recovery inputs lack an authorized workflow
	// owner. Still allow observation of accepted turns and their receipts.
	if i.Settings.UnboundImplementation() && (w.Phase == "pending" || w.Phase == "dispatching") && domain.WorkQueueRecoveryInput(w) {
		return true, nil
	}
	if historicalRootFailure(i, w) {
		return true, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Historical delivered task failure; do not replay", s.d.Now().UTC())
	}
	if i.State == "completed" && strings.HasPrefix(i.Error, manualInterventionPrefix) {
		if w.Phase == "finished" && (w.Outcome == "failed" || w.Outcome == "delivery_unknown") {
			return true, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Failure escalated for manual intervention", s.d.Now().UTC())
		}
		return true, nil
	}
	if i.State == "completed" && i.Outcome == "completed" && i.Settings.AutoMerge && w.Phase == "finished" && (w.Outcome == "failed" || w.Outcome == "delivery_unknown") {
		saved, err := s.followupRuntimeError(ctx, i, "input", fmt.Errorf("agent request %s %s: %s", w.ID, w.Outcome, w.ErrorMessage))
		if err != nil {
			return true, err
		}
		if !saved {
			current, found, err := s.d.Store.GetWorkQueueItem(ctx, i.ID)
			if err != nil {
				return true, err
			}
			// Keep the callback observable after losing to PR admission or
			// another revision. Only a verified current fence permits retirement.
			if !found || current.State != "completed" || current.LeadSessionID != i.LeadSessionID || current.PRCycle != i.PRCycle || !strings.HasPrefix(current.Error, manualInterventionPrefix) {
				return true, nil
			}
		}
		return true, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Failure escalated for manual intervention", s.d.Now().UTC())
	}
	if i.State == "completed" {
		// Attention can outlive a successful item even without auto-merge.
		// Keep its unfinished receipts subject to Stop and pause observation.
		_, attention := domain.WorkQueueAttentionItem(w)
		if i.Outcome == "cancelled" || i.CancelRequested {
			return true, nil
		}
		if w.Phase == "finished" || !i.Settings.AutoMerge && !attention {
			return false, nil
		}
		_, paused, err := s.d.Store.GetWorkQueuePause(ctx, i.ID)
		if err != nil {
			return false, err
		}
		if paused {
			return true, nil
		}
	}
	q, _, err := s.d.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil {
		return true, err
	}
	if !q.Running || i.CancelRequested || i.Phase == "paused" || i.Phase == "stopping" {
		return true, nil
	}
	// Failed accepted work cannot be safely replayed as a fresh prompt. Route
	// its failure to a person before its completion callback wakes any agent.
	if w.Phase == "finished" && (w.Outcome == "failed" || w.Outcome == "delivery_unknown") {
		retainedLead := false
		if i.LeadSessionID == "" && w.ID == domain.WorkQueueLeadRequestID(i.ID) && w.Operation == "spawn" && w.CallerSessionID == i.OrchestratorID && w.TargetSessionID != "" {
			lead, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID)
			if err != nil {
				return true, err
			}
			if found && lead.ProjectID == i.ProjectID && lead.ClientRequestID == domain.CoordinationWorkDeliveryID(w.ID) {
				i.LeadSessionID, retainedLead = lead.ID, true
			}
		}
		// A later failed input must survive recovery of the original interruption.
		replace := !strings.HasPrefix(i.Error, manualInterventionPrefix) || strings.HasPrefix(i.Error, interruptedRootPrefix)
		if replace || retainedLead {
			i.Phase = "blocked"
			if replace {
				i.Error = manualInterventionPrefix + "agent request " + w.ID + " " + w.Outcome + ". " + domain.BoundCoordinationText(w.ErrorMessage, 700)
			}
			if _, err := s.save(ctx, i); err != nil {
				return true, err
			}
		}
		// Retire the callback durably so a person's later Retry cannot deliver
		// this old failure or immediately block the recovered item again.
		return true, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Failure escalated for manual intervention", s.d.Now().UTC())
	}
	if strings.HasPrefix(i.Error, manualInterventionPrefix) {
		return true, nil
	}
	return false, nil
}

// A successfully delivered item's original failed root remains historical in
// later PR cycles. Unknown delivery and newer owned-input failures stay fenced.
func historicalRootFailure(item domain.WorkQueueItem, work domain.CoordinationWork) bool {
	return work.ID == domain.WorkQueueLeadRequestID(item.ID) && work.Outcome == "failed" &&
		(item.PRCycle > 0 || item.State == "completed" && item.Outcome == "completed")
}

// observeFailedInputs discovers callback-free failures before restoration,
// readiness or admission can advance either an active cycle or its follow-up.
func (s *Service) observeFailedInputs(ctx context.Context, item domain.WorkQueueItem) (domain.WorkQueueItem, bool, error) {
	rows, err := s.d.Store.ListFailedWorkQueueInputs(ctx, item.ID)
	if err != nil {
		return item, false, err
	}
	if len(rows) == 0 {
		return item, false, nil
	}
	for _, work := range rows {
		if _, err := s.HoldWork(ctx, work); err != nil {
			return item, false, err
		}
	}
	current, found, err := s.d.Store.GetWorkQueueItem(ctx, item.ID)
	if err != nil || !found {
		return domain.WorkQueueItem{}, false, err
	}
	return current, current.Revision != item.Revision, nil
}

// Start listens for coalesced CDC wakeups; the safety sweep recovers missed
// notifications. A slow host/project cannot block scheduling another project.
func (s *Service) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		var workers sync.WaitGroup
		defer workers.Wait()

		// An entry owns one project worker. Its value records whether a sweep
		// reached that worker while it was busy. A global wake on completion
		// would mark other busy projects pending and keep waking them in turn.
		var mu sync.Mutex
		pending := make(map[domain.ProjectID]bool)
		runProject := func(project domain.ProjectID) {
			for {
				changed, err := s.Reconcile(ctx, project)
				if err != nil && ctx.Err() == nil && !errors.Is(err, domain.ErrWorkQueueConflict) && !errors.Is(err, errRecoveryPending) {
					_ = s.d.Store.SetWorkQueueError(ctx, project, domain.BoundCoordinationText(err.Error(), 1000), s.d.Now().UTC())
				}
				if changed || errors.Is(err, domain.ErrWorkQueueConflict) {
					s.WakeProject(project)
				}

				// Consume a pending pass or retire atomically with sweep admission.
				mu.Lock()
				if !pending[project] || ctx.Err() != nil {
					delete(pending, project)
					mu.Unlock()
					return
				}
				pending[project] = false
				mu.Unlock()
			}
		}
		var projects []domain.ProjectID
		for {
			queues, err := s.d.Store.ListScheduledWorkQueues(ctx, projects...)
			if err != nil && ctx.Err() == nil {
				slog.Warn("work queue: list", "error", err)
			}
			for _, q := range queues {
				mu.Lock()
				if _, busy := pending[q.ProjectID]; busy {
					pending[q.ProjectID] = true
					mu.Unlock()
					continue
				}
				pending[q.ProjectID] = false
				mu.Unlock()
				workers.Go(func() { runProject(q.ProjectID) })
			}
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
				projects = s.takeWakeProjects()
			case <-ticker.C:
				projects = nil
			}
		}
	}()
	return done
}

// Reconcile advances persisted facts, never relying on a remembered agent ping.
func (s *Service) Reconcile(ctx context.Context, project domain.ProjectID) (bool, error) {
	if !s.DispatchGate.Enter() {
		return false, nil
	}
	defer s.DispatchGate.Leave()
	// Notice retries are independent of workflow failure budgets and queue errors.
	defer func() {
		if err := s.reconcileStateNotice(ctx, project); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "work queue: state notice", "project", project, "error", err)
		}
	}()
	q, ok, err := s.d.Store.GetWorkQueue(ctx, project)
	if err != nil || !ok {
		return false, err
	}
	p, ok, err := s.d.Store.GetProject(ctx, string(project))
	if err != nil || !ok {
		return false, err
	}
	if !p.ArchivedAt.IsZero() && q.Running {
		q, err = s.d.Store.SetWorkQueueRunning(ctx, project, q.Revision, false, "ready", s.d.Now().UTC())
		if err != nil {
			return false, err
		}
	}
	followups, err := s.d.Store.ListWorkQueueFollowupOwners(ctx, project)
	if err != nil {
		return false, err
	}
	changedAny := false
	for _, i := range followups {
		if q.Running && !i.CancelRequested {
			if i.ObsoleteAgents {
				continue
			}
			if held, err := budgetBlocked(ctx, s.d.Store, i.ID); err != nil {
				return changedAny, err
			} else if held {
				continue
			}
		}
		current, observed, err := s.observeFailedInputs(ctx, i)
		if err != nil {
			return changedAny, err
		}
		changedAny = changedAny || observed
		if current.State != "completed" {
			continue
		}
		changed, err := s.reconcileFollowup(ctx, current)
		if err != nil {
			return changedAny, err
		}
		changedAny = changedAny || changed
	}
	items, err := s.d.Store.ListActiveAndFailedWorkQueueItems(ctx, project)
	if err != nil {
		return changedAny, err
	}
	for _, i := range items {
		// A retired selection still owns its lane until explicit cleanup.
		// Do not resume a paused controller or generate more assignment input.
		if i.ObsoleteAgents && q.Running && !i.CancelRequested && i.Phase != "stopping" {
			continue
		}
		if !i.ObsoleteAgents && !i.Settings.UnboundImplementation() && i.DispatchAccepted && i.LeadSessionID != "" && i.OrchestratorID != "" {
			// FYI delivery never spends the task's retry budget or gates progress.
			if err := s.d.Runtime.NotifyStarted(ctx, i); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "work queue: started notice", "item", i.ID, "error", err)
			}
		}
		s.notifyManualIntervention(ctx, i)
		if i.State == "completed" {
			continue
		}
		if startupFailure(i) {
			s.notifyStartupFailure(ctx, i, i.Error)
		}
		if i.State != "in_progress" {
			continue
		}
		if q.Running && !i.CancelRequested && i.Phase != "stopping" {
			if held, err := budgetBlocked(ctx, s.d.Store, i.ID); err != nil {
				return changedAny, err
			} else if held {
				continue
			}
		}
		// Callback-free queue inputs disappear from coordination's outstanding
		// list after completion. Observe their durable failures before readiness or
		// active-lead progress can clear attention or release the lane.
		current, observed, err := s.observeFailedInputs(ctx, i)
		if err != nil {
			return changedAny, err
		}
		changedAny = changedAny || observed
		if current.State != "in_progress" {
			continue
		}
		i = current
		cleanup := i.CancelRequested || i.Phase == "stopping"
		if cleanup && i.RuntimeFailures >= runtimeRetryLimit && strings.HasPrefix(i.Error, manualInterventionPrefix) {
			continue
		}
		// CDC traffic cannot turn runtime or cleanup failures into a tight retry loop.
		if (q.Running || cleanup) && i.RuntimeFailures > 0 && i.RuntimeFailures < runtimeRetryLimit && s.d.Now().Before(i.UpdatedAt.Add(time.Duration(i.RuntimeFailures)*30*time.Second)) {
			continue
		}
		shutdown := !q.Running || cleanup
		if shutdown && !cleanup {
			// A new Stop must act immediately, with its own cleanup budget.
			i.RuntimeFailures = 0
		}
		changed, err := s.reconcileItem(ctx, q, i)
		changedAny = changedAny || changed
		if err != nil {
			if errors.Is(err, domain.ErrWorkQueueConflict) || ctx.Err() != nil {
				return changedAny, err
			}
			if !shutdown {
				if held, readErr := budgetBlocked(ctx, s.d.Store, i.ID); readErr != nil {
					return changedAny, readErr
				} else if held {
					continue
				}
			}
			if errors.Is(err, errRecoveryPending) || errors.Is(err, domain.ErrTaskCostLimitReached) || errors.Is(err, domain.ErrTaskGroupBudget) {
				// A local wait must skip success-reset logic and allow other lanes.
				continue
			}
			intent, _, intentErr := s.d.Store.GetWorkQueue(ctx, i.ProjectID)
			if intentErr != nil {
				return changedAny, intentErr
			}
			if !intent.Running && !shutdown {
				// Startup work superseded by Stop is not a shutdown failure.
				continue
			}
			// Keep the original operation/lead identity. Never ask an LLM to repair
			// infrastructure, and never replay a turn with uncertain acceptance.
			attention := strings.HasPrefix(i.Error, workflowAttentionPrefix)
			manualReason, _, _ := strings.Cut(i.Error, stopFailureDetail)
			kind := "workflow"
			if shutdown {
				kind, i.Phase = "shutdown", "stopping"
			}
			i.RuntimeFailures++
			diagnostic := fmt.Sprintf("Retrying %s operation (%d/%d): %s", kind, i.RuntimeFailures, runtimeRetryLimit, domain.BoundCoordinationText(err.Error(), 700))
			// A transient lookup failure must leave the original block recognizable
			// on the next pass. RuntimeFailures and UpdatedAt still enforce backoff.
			if shutdown || !continuationBlock(i) {
				i.Error = diagnostic
			}
			if attention && !shutdown {
				// Keep blocked attention eligible for reconciliation after backoff.
				i.Error = workflowAttentionPrefix + diagnostic
			}
			if i.RuntimeFailures >= runtimeRetryLimit {
				if !shutdown {
					i.Phase = "blocked"
				}
				diagnostic = kind + " operation failed after three attempts. " + domain.BoundCoordinationText(err.Error(), 700)
				i.Error = manualInterventionPrefix + diagnostic
			}
			if shutdown && strings.HasPrefix(manualReason, manualInterventionPrefix) {
				// Cleanup diagnostics cannot erase the original human-only block.
				i.Error = domain.BoundCoordinationText(manualReason+stopFailureDetail+diagnostic, 1000)
			}
			changed, err = s.save(ctx, i)
			if err != nil {
				return changedAny, err
			}
			changedAny = changedAny || changed
			continue
		}
		if i.RuntimeFailures > 0 && (i.Phase == "running" || i.Phase == "starting") {
			current, found, err := s.d.Store.GetWorkQueueItem(ctx, i.ID)
			if err != nil {
				return changedAny, err
			}
			if found && current.RuntimeFailures > 0 && current.LeadSessionID == i.LeadSessionID && q.Running && (current.Phase == "running" || current.Phase == "starting") && !strings.HasPrefix(current.Error, manualInterventionPrefix) {
				current.RuntimeFailures = 0
				if strings.HasPrefix(current.Error, "Retrying workflow operation (") {
					current.Error = ""
				}
				changed, err = s.save(ctx, current)
				if err != nil {
					return changedAny, err
				}
				changedAny = changedAny || changed
			}
		}
	}
	// Existing work may have released a lane above. Admit tracked follow-ups
	// before claiming pending starts so a busy queue cannot starve them.
	for _, i := range items {
		if i.State != "completed" {
			continue
		}
		reopened, err := s.d.Store.ReopenWorkQueueItemForPR(ctx, i, q.Generation, s.d.Now().UTC())
		if err != nil {
			return changedAny, err
		}
		changedAny = changedAny || reopened
	}
	q, _, err = s.d.Store.GetWorkQueue(ctx, project)
	if err != nil || !q.Running || q.Error != "" {
		return changedAny, err
	}
	attempt := s.d.NewID()
	_, claimed, err := s.d.Store.ClaimWorkQueueItem(ctx, project, attempt, "queue-start-"+attempt, s.d.Now().UTC())
	return changedAny || claimed, err
}
func (s *Service) save(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	i.UpdatedAt = s.d.Now().UTC()
	err := s.d.Store.UpdateWorkQueueItem(ctx, i)
	if err == nil && startupFailure(i) {
		s.notifyStartupFailure(ctx, i, i.Error)
	}
	if err == nil {
		s.notifyManualIntervention(ctx, i)
	}
	if err == nil && i.State == "completed" {
		s.mergeMu.Lock()
		delete(s.mergeAfter, i.ID)
		s.mergeMu.Unlock()
	}
	return err == nil, err
}

func continuationBlock(i domain.WorkQueueItem) bool {
	return i.Phase == "blocked" && (strings.HasPrefix(i.Error, interruptedRootPrefix) || startupFailure(i))
}

func (s *Service) reconcileItem(ctx context.Context, q domain.ProjectWorkQueue, i domain.WorkQueueItem) (bool, error) {
	interrupted := i.Phase == "blocked" && strings.HasPrefix(i.Error, interruptedRootPrefix)
	if q.Running && !i.CancelRequested && i.Phase != "stopping" && strings.HasPrefix(i.Error, manualInterventionPrefix) && !interrupted {
		if i.Phase != "blocked" {
			i.Phase = "blocked"
			return s.save(ctx, i)
		}
		return false, nil
	}
	lead, found, err := s.d.Runtime.Lead(ctx, i.ID)
	if err != nil {
		return false, err
	}
	// An indefinite hold owns its lane without entering queue stop/resume or
	// turning the intentional interruption into a permanent startup failure.
	if found && q.Running && !i.CancelRequested && i.Phase != "stopping" &&
		(lead.TaskCostLimitReached || lead.TaskLifecycle == domain.TaskOnHold || lead.TaskOperationID != "") {
		if i.Phase == "starting" {
			root, found, err := s.d.Runtime.Work(ctx, domain.WorkQueueLeadRequestID(i.ID))
			if err != nil {
				return false, err
			}
			if found && root.TargetSessionID == lead.ID && (root.Phase == "running" || root.Phase == "finished") {
				// The initialized lead owns its lane, not the project's startup
				// slot. Record its receipt even while execution remains held.
				i.LeadSessionID = lead.ID
				if root.Phase == "finished" && root.Outcome != "completed" && !intentionallyHeldRoot(i, root) {
					i.Phase, i.Error = "blocked", "Task startup failed: "+root.ErrorMessage
				} else {
					i.Phase, i.DispatchAccepted = "running", true
				}
				return s.saveRestoration(ctx, i)
			}
		}
		return false, nil
	}
	if found && i.LeadSessionID != lead.ID {
		i.LeadSessionID = lead.ID
		return s.saveRestoration(ctx, i)
	}
	// Re-read intent after potentially slow runtime calls.
	q, _, err = s.d.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil {
		return false, err
	}
	if !q.Running || i.CancelRequested || i.Phase == "stopping" {
		starting, err := s.d.Runtime.Starting(ctx, i)
		if err != nil {
			return false, err
		}
		if starting {
			// Startup is still allowed to settle, so retain the lane without
			// treating this expected wait as a failure or churning CDC updates.
			if i.Phase == "stopping" {
				return false, nil
			}
			i.Phase = "stopping"
			return s.save(ctx, i)
		}
		pause, paused, err := s.d.Store.GetWorkQueuePause(ctx, i.ID)
		if err != nil {
			return false, err
		}
		if i.Phase == "paused" && !i.CancelRequested {
			// Recovery can mark a live controller paused before any shutdown.
			if !found || paused && pause.Stopped {
				return false, nil
			}
		}
		generation := q.Generation
		if paused {
			// Partial restoration retains the original owners and assignments.
			// A new intent epoch must not recapture only the restored subset,
			// including when a failed second Stop is retried in phase stopping.
			generation = pause.Generation
		}
		if found {
			if err := s.d.Runtime.Stop(ctx, i, generation); err != nil {
				return false, fmt.Errorf("stop task: %w", err)
			}
		}
		if i.CancelRequested {
			if err := s.d.Runtime.Cancel(ctx, i.ID); err != nil {
				return false, fmt.Errorf("cancel task: %w", err)
			}
			now := s.d.Now().UTC()
			i.State = "completed"
			i.Phase = "completed"
			i.Outcome = "cancelled"
			i.CompletedAt = &now
		} else {
			i.Phase = "paused"
		}
		i.RuntimeFailures = 0
		if i.ObsoleteAgents || strings.HasPrefix(i.Error, manualInterventionPrefix) {
			i.Error, _, _ = strings.Cut(i.Error, stopFailureDetail)
		} else {
			i.Error = ""
		}
		return s.save(ctx, i)
	}
	// Start can race the queue intent read above. Never restore a retired selection.
	if i.ObsoleteAgents {
		return false, nil
	}
	if i.Phase == "paused" {
		if i.Settings.UnboundImplementation() {
			return false, nil
		}
		if !found {
			active, err := s.d.Store.ListActiveWorkQueueItems(ctx, i.ProjectID)
			if err != nil {
				return false, err
			}
			for _, other := range active {
				if other.ID != i.ID && other.Phase == "starting" {
					return false, nil
				}
			}
			i.Phase = "starting"
			// A group hold can park a reservation before its lead exists.
			// Continue that same attempt only after explicit release.
			if i.LastTaskHoldAt == nil || i.TaskGroupID == "" {
				i.Attempt = s.d.NewID()
				i.DispatchID = "queue-start-" + i.Attempt
				i.DispatchAccepted = false
				i.OrchestratorID = ""
			}
			return s.saveRestoration(ctx, i)
		}
		if err := s.d.Runtime.Resume(ctx, i, q.Generation); err != nil {
			if errors.Is(err, errRecoveryPending) {
				return false, nil
			}
			return false, err
		}
		root, found, err := s.d.Runtime.Work(ctx, domain.WorkQueueLeadRequestID(i.ID))
		if err != nil {
			return false, err
		}
		i.Phase = "running"
		// Stop can win after launch but before starting reconciliation saves
		// acceptance. Restore it only from confirmed startup of this same lead.
		if found && root.TargetSessionID == i.LeadSessionID &&
			(root.Phase == "running" || root.Phase == "finished" && root.Outcome == "completed") {
			i.DispatchAccepted = true
		}
		if found && (root.Phase == "pending" || root.Phase == "dispatching") {
			active, err := s.d.Store.ListActiveWorkQueueItems(ctx, i.ProjectID)
			if err != nil {
				return false, err
			}
			for _, other := range active {
				if other.ID != i.ID && other.Phase == "starting" {
					return false, nil
				}
			}
			i.Phase = "starting"
		}
		i.ResumeGeneration = q.Generation
		if i.RuntimeFailures == 0 {
			i.Error = ""
		}
		return s.saveRestoration(ctx, i)
	}
	// Check both orderings: the person may continue before we observe the
	// interruption, or after we have saved the block (including at startup).
	if i.Phase == "blocked" && !continuationBlock(i) {
		return s.reconcileBlocked(ctx, i, found)
	}
	root, rootFound, err := s.d.Runtime.Work(ctx, domain.WorkQueueLeadRequestID(i.ID))
	if err != nil {
		return false, err
	}
	if found && rootFound && root.Phase == "finished" && root.Outcome == "interrupted" &&
		i.ResumeGeneration == 0 && i.PRCycle == 0 && !intentionallyHeldRoot(i, root) && !lead.ExecutionBlocked() && !lead.IsTerminated {
		pause, paused, err := s.d.Store.GetWorkQueuePause(ctx, i.ID)
		if err != nil {
			return false, err
		}
		continued, err := humanContinuedRoot(ctx, s.d.Store, i, root, pause)
		if err != nil {
			return false, err
		}
		if continued {
			if uncertain, err := s.d.Store.UncertainWorkQueueInput(ctx, i.ID); err != nil || uncertain != "" {
				return false, err
			}
			i.Error, i.RuntimeFailures, i.DispatchAccepted = "", 0, true
			// Persist the accepted continuation before restoration can clear
			// the pause. A restart between those writes must not retry the root.
			i.ResumeGeneration = q.Generation
			if paused {
				// A Stop may have captured the lead before this pass observed
				// the prompt. Restore those controllers before allowing new work.
				i.Phase = "paused"
			} else {
				i.Phase = "running"
			}
			return s.save(ctx, i)
		}
	}
	if interrupted {
		return false, nil
	}
	if i.Phase == "blocked" {
		return s.reconcileBlocked(ctx, i, found)
	}
	if i.Phase == "starting" {
		if rootFound && root.Phase == "finished" && (root.Outcome != "completed" && !intentionallyHeldRoot(i, root) || root.TargetSessionID == "") {
			i.Phase = "blocked"
			if root.TargetSessionID != "" {
				i.LeadSessionID = root.TargetSessionID
			}
			i.Error = "Task startup failed: " + root.ErrorMessage
			return s.save(ctx, i)
		}
		if i.Settings.WorkflowRef != "" && rootFound && found && root.TargetSessionID == lead.ID && root.Phase == "pending" {
			i.LeadSessionID, i.Phase = lead.ID, "running"
			return s.save(ctx, i)
		}
		if rootFound && (root.Phase == "running" || root.Phase == "finished") && root.TargetSessionID != "" {
			i.LeadSessionID = root.TargetSessionID
			i.Phase = "running"
			i.DispatchAccepted = true
			return s.save(ctx, i)
		}
		if i.Settings.UnboundImplementation() {
			// A pre-upgrade claim without a request or lead has nothing to
			// reconcile. Keep its lane and attempt, but free the project startup slot.
			if !rootFound && !found && i.LeadSessionID == "" && !i.DispatchAccepted {
				i.Phase = "blocked"
				i.Error = manualInterventionPrefix + "This item was claimed before the workflow upgrade and has no lead. Cancel it and create a new item with the intended workflow."
				return s.save(ctx, i)
			}
			return false, nil
		}
		if i.OrchestratorID == "" {
			id, err := s.d.Runtime.Orchestrator(ctx, i.ProjectID)
			if err != nil {
				return false, err
			}
			i.OrchestratorID = id
			return s.save(ctx, i)
		}
		// Launch uses the same durable root request on every reconciliation.
		// Coordination performs queue/stop admission again before spawning.
		_, err := s.d.Runtime.Launch(ctx, i)
		return false, err
	}
	if rootFound && root.Phase == "finished" && root.Outcome != "completed" && i.ResumeGeneration == 0 && i.PRCycle == 0 && !intentionallyHeldRoot(i, root) {
		i.Phase = "blocked"
		i.Error = manualInterventionPrefix + fmt.Sprintf("task request %s. %s", root.Outcome, root.ErrorMessage)
		return s.save(ctx, i)
	}
	if i.Settings.TaskType.WithDefault() == domain.TaskImplementation || i.Settings.WorkflowRef != "" {
		if !i.DispatchAccepted && rootFound && root.AcceptedAt != nil && root.TargetSessionID == i.LeadSessionID {
			i.DispatchAccepted = true
			return s.save(ctx, i)
		}
		return false, nil
	}
	if found {
		checks := s.itemChecks()
		ready, err := checks.Ready(ctx, i)
		if err != nil {
			return false, err
		}
		if ready {
			now := s.d.Now().UTC()
			i.State = "completed"
			i.Phase = "completed"
			i.Outcome = "completed"
			i.CompletedAt = &now
			i.Error = ""
			return s.save(ctx, i)
		}
		return s.reconcileAttention(ctx, i, checks)
	}
	return false, nil
}

func (s *Service) reconcileBlocked(ctx context.Context, i domain.WorkQueueItem, found bool) (bool, error) {
	if i.Settings.TaskType.WithDefault() == domain.TaskImplementation || i.Settings.WorkflowRef != "" {
		return false, nil
	}
	if found {
		checks := s.itemChecks()
		ready, err := checks.Ready(ctx, i)
		// Retain the existing blocked diagnostic until readiness is proven.
		if err == nil && ready {
			now := s.d.Now().UTC()
			i.State = "completed"
			i.Phase = "completed"
			i.Outcome = "completed"
			i.CompletedAt = &now
			i.Error = ""
			return s.save(ctx, i)
		}
		if strings.HasPrefix(i.Error, workflowAttentionPrefix) {
			return s.reconcileAttention(ctx, i, checks)
		}
	}
	return false, nil
}

func (s *Service) reconcileAttention(ctx context.Context, i domain.WorkQueueItem, checks itemChecks) (bool, error) {
	progress, err := checks.Progress(ctx, i)
	if err != nil {
		return false, err
	}
	queue, found, err := s.d.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil {
		return false, err
	}
	current, foundItem, err := s.d.Store.GetWorkQueueItem(ctx, i.ID)
	if err != nil {
		return false, err
	}
	if !found || !foundItem || !queue.Running || current.CancelRequested || current.State != "in_progress" || current.Phase == "paused" || current.Phase == "stopping" {
		return false, nil
	}
	if current.Revision != i.Revision {
		return false, domain.ErrWorkQueueConflict
	}
	if progress.State == "manual_intervention" {
		i.Phase, i.Error = "blocked", progress.Reason
		return s.save(ctx, i)
	}
	if progress.State == "needs_attention" {
		if i.RuntimeFailures > 0 {
			// Retrying delivery must reach the runtime before the budget is reset;
			// merely restoring the attention text is not successful recovery.
			if err := s.d.Runtime.NotifyAttention(ctx, i, progress); err != nil {
				return false, err
			}
			i.Phase, i.Error, i.RuntimeFailures = "blocked", progress.Reason, 0
			return s.save(ctx, i)
		}
		if i.Phase != "blocked" || i.Error != progress.Reason {
			i.Phase, i.Error = "blocked", progress.Reason
			return s.save(ctx, i)
		}
		// The runtime saves one notification identity per ended request boundary;
		// repeated CDC events/restarts return that record rather than waking again.
		return false, s.d.Runtime.NotifyAttention(ctx, i, progress)
	}
	if strings.HasPrefix(i.Error, workflowAttentionPrefix) && (progress.State == "active" || progress.State == "waiting") {
		i.Phase, i.Error, i.RuntimeFailures = "running", "", 0
		return s.save(ctx, i)
	}
	return false, nil
}

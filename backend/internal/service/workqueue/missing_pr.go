package workqueue

import (
	"context"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

const (
	recoverMissingPR = "recover_missing_pr"
	missingPRBlock   = manualInterventionPrefix + "the lead finished without a tracked pull request after a reminder. Check the lead's reply, resolve any publishing restrictions and claim the PR before retrying this item."
)

// A new turn, queue restart, supervisor replacement or Retry must not renew
// the allowance. The coordination receipt is the durable record of the attempt.
func missingPRRequestID(item domain.WorkQueueItem) string {
	return domain.WorkQueueMissingPRPrefix + workflow.Identity(item.ID, item.PRCycle)
}

func isMissingPRRequest(w domain.CoordinationWork, item domain.WorkQueueItem) bool {
	return domain.WorkQueueMissingPRReminder(w) && w.ID == missingPRRequestID(item) &&
		w.TargetSessionID == item.LeadSessionID && w.MessageMetadata.WorkItemID == item.ID
}

func completedQueueRetry(item domain.WorkQueueItem, mode domain.SessionMode, requests []domain.CoordinationWork) (domain.CoordinationWork, bool) {
	if item.Attempt == "" {
		return domain.CoordinationWork{}, false
	}
	id := queueRetryRequestID(item, item.ResumeGeneration)
	for _, w := range requests {
		if w.ID != id {
			continue
		}
		accepted := w.TargetMode == domain.NormalizeSessionMode(mode) && w.AcceptedAt != nil &&
			(w.TargetMode == domain.SessionModeChat && w.TargetTurnID != "" || w.TargetMode == domain.SessionModeTUI && w.TargetLaunchID != "")
		return w, accepted && domain.WorkQueueFollowup(w) && w.MessageMetadata.WorkItemID == item.ID &&
			w.TargetSessionID == item.LeadSessionID && w.Phase == "finished" && w.Outcome == "completed" && w.CompletedAt != nil
	}
	return domain.CoordinationWork{}, false
}

// The queue requires either a ready PR or a merged PR regardless of review
// settings. Only an ordinary completion can authorize a corrective turn.
func missingPRProgress(item domain.WorkQueueItem, task domain.Session, assignment domain.CoordinationWork, turn domain.ConversationTurn, requests []domain.CoordinationWork) Progress {
	unknown := Progress{State: "unknown"}
	if item.Settings.UnboundImplementation() || item.State != "in_progress" || item.Phase != "running" || item.CancelRequested ||
		item.RuntimeFailures != 0 || item.Error != "" || item.ObsoleteAgents || task.ID != item.LeadSessionID ||
		task.ExecutionBlocked() || task.NeedsResume || (task.InteractionState != "" && task.InteractionState != "available") ||
		task.StatusReadiness != "ready" {
		return unknown
	}
	id := missingPRRequestID(item)
	last := assignment
	for _, w := range requests {
		// The queue scheduler owns unretired input failures. It may not
		// have recorded its manual intervention yet.
		if w.Outcome == "failed" && w.WakeState == "unavailable" && (w.WakeError == "" || w.WakeError == "Managed by project work queue") {
			return unknown
		}
		if w.ID == id {
			if !isMissingPRRequest(w, item) || w.Phase != "finished" || w.Outcome != "completed" {
				return unknown
			}
			last = w
		}
	}
	if domain.NormalizeSessionMode(task.Mode) == domain.SessionModeChat {
		if turn.State != domain.TurnStateCompleted || turn.ID == "" || turn.HandledBySessionID != task.ID {
			return unknown
		}
	} else if last.TargetMode != domain.SessionModeTUI || last.TargetLaunchID == "" || last.TargetLaunchID != task.Metadata.RuntimeLaunchID ||
		last.CompletedAt == nil || task.Metadata.LatestUserPromptAt.After(*last.CompletedAt) {
		return unknown
	}
	if last.ID == id {
		return Progress{State: "manual_intervention", Reason: missingPRBlock, requireNoPR: true}
	}
	return Progress{State: recoverMissingPR, Boundary: id, Reason: missingPRAttention}
}

func (r SessionRuntime) requestMissingPR(ctx context.Context, item domain.WorkQueueItem, p Progress) error {
	if r.Coordination == nil {
		return ErrNoticeNotScheduled
	}
	message := domain.WorkQueueWorkflowInstructions(item) + "\n\nYour turn ended without a tracked pull request. Recheck the original brief. Distinguish requirements on the software from restrictions on publishing your work. Preserve completed work and verify any remaining changes. Check for an existing PR before opening one. If authorized, push and open or update the PR, then claim it. If a human restriction, ambiguity or genuine blocker prevents publishing, stop and explain the specific conflict to the user."
	w, err := r.Coordination.TrackQueueInput(ctx, p.Boundary, item.LeadSessionID, message, queueFollowupMetadata(item, p.Boundary, p.Reason))
	// These admission checks run before the insert. A storage or transport
	// error may instead mean a committed reservation whose reply was lost.
	if errors.Is(err, domain.ErrTaskCostLimitReached) || errors.Is(err, domain.ErrTaskExecutionClosed) ||
		errors.Is(err, domain.ErrTaskOperationActive) || errors.Is(err, domain.ErrWorkQueueConflict) {
		return errors.Join(ErrNoticeNotScheduled, err)
	}
	if err == nil && !isMissingPRRequest(w, item) {
		return domain.ErrCoordinationRequestConflict
	}
	return err
}

// Recheck immediately before asynchronous dispatch, including after restart.
// The coordination service observes any earlier Chat acceptance before retiring
// a superseded dispatch.
func (s *Service) missingPRCurrent(ctx context.Context, w domain.CoordinationWork) (bool, error) {
	item, found, err := s.d.Store.GetWorkQueueItem(ctx, w.MessageMetadata.WorkItemID)
	if err != nil || !found || !isMissingPRRequest(w, item) {
		return false, err
	}
	checks, ok := s.itemChecks().(*leadChecks)
	if !ok {
		return false, nil
	}
	task, err := checks.leadSession(ctx, item.LeadSessionID)
	if err != nil || len(task.PRs) != 0 {
		return false, err
	}
	// Recovery probes and temporary holds cannot prove supersession.
	if task.StatusReadiness != "ready" || task.TaskLifecycle == domain.TaskOnHold || task.TaskCostLimitReached || task.WorkQueueHeld ||
		task.InteractionState == "checkpoint" || task.InteractionState == "transition" || task.Activity.State.NeedsInput() ||
		task.Metadata.ConversationCheckpointUnsettled || item.Phase == "paused" || item.Phase == "stopping" {
		return false, coordination.ErrDeliveryDeferred
	}
	p, err := checks.progress(ctx, item, w.ID)
	if err == nil && p.State == "active" {
		return false, coordination.ErrDeliveryDeferred
	}
	return p.State == recoverMissingPR && p.Boundary == w.ID, err
}

package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

const manualInterventionPrefix = "Manual intervention required: "

const unsupportedReviewFeedbackReason = manualInterventionPrefix + "automatic review feedback delivery requires a Chat lead; this lead uses TUI. A person must address the feedback or switch the lead to Chat. No feedback was queued and agents must not repeatedly message or restart the lead."

const workflowAttentionPrefix = "Queue workflow needs attention: "
const missingPRAttention = workflowAttentionPrefix + "the lead finished its turn without a tracked pull request."

// Inspection is a read-only, item-scoped view of the saved workflow and receipts.
type Inspection struct {
	mergeAttention string
	Item           domain.WorkQueueItem
	Queue          domain.ProjectWorkQueue
	Lead           *domain.Session
	Requests       []domain.CoordinationWork
	Reviews        []domain.CurrentHeadReviewRun
}

// Progress distinguishes proven ended work from active or uncertain ownership.
type Progress struct {
	State       string
	Boundary    string
	Reason      string
	Supervisor  domain.SessionID
	requireNoPR bool
}

func (s *Service) supervisionItem(ctx context.Context, id string, caller domain.SessionID, write bool) (domain.WorkQueueItem, error) {
	item, err := s.Item(ctx, "", id)
	if err != nil {
		return item, err
	}
	if caller == "" {
		return item, apierr.Forbidden("WORK_QUEUE_SCOPE", "An attributed queue session is required")
	}
	session, found, err := s.d.Store.GetSession(ctx, caller)
	if err != nil {
		return item, err
	}
	if !found || session.ProjectID != item.ProjectID || (write && (session.IsTerminated || session.TaskAgentLocked || session.TaskAgentArchived)) {
		return item, apierr.Forbidden("WORK_QUEUE_SCOPE", "The caller does not belong to this active queue workflow")
	}
	if session.Kind == domain.KindOrchestrator {
		supervisor, err := s.d.Store.WorkQueueSupervisor(ctx, item.ID)
		if err != nil {
			return item, err
		}
		if caller != supervisor {
			return item, apierr.Forbidden("WORK_QUEUE_SCOPE", "Only this item's orchestrator can supervise its lead")
		}
	} else {
		owned, found, err := s.d.Store.WorkQueueItemForSession(ctx, caller)
		if err != nil {
			return item, err
		}
		if write || !found || owned.ID != item.ID || owned.ProjectID != item.ProjectID {
			return item, apierr.Forbidden("WORK_QUEUE_SCOPE", "Only this item's orchestrator can supervise its lead")
		}
	}
	if write {
		if _, err := s.project(ctx, item.ProjectID, true); err != nil {
			return item, err
		}
		q, found, err := s.d.Store.GetWorkQueue(ctx, item.ProjectID)
		if err != nil {
			return item, err
		}
		if strings.HasPrefix(item.Error, manualInterventionPrefix) {
			return item, apierr.Conflict("WORK_QUEUE_MANUAL_INTERVENTION", "This item requires human intervention; do not send recovery or diagnostic work to its lead", nil)
		}
		followup := item.State == "completed" && item.Outcome == "completed" && item.Settings.AutoMerge
		if !found || !q.Running || (item.State != "in_progress" && !followup) || item.CancelRequested || item.Phase == "paused" || item.Phase == "stopping" || item.LeadSessionID == "" {
			return item, apierr.Conflict("WORK_QUEUE_HELD", "The item is stopped, cancelled or has no active workflow; do not restart or replace it", nil)
		}
	}
	return item, nil
}

// Inspect never starts/resumes a controller or reads unrelated sessions.
func (s *Service) Inspect(ctx context.Context, id string, caller domain.SessionID) (Inspection, error) {
	item, err := s.supervisionItem(ctx, id, caller, false)
	if err != nil {
		return Inspection{}, err
	}
	out, err := s.d.Runtime.Inspect(ctx, item)
	if err != nil {
		return out, err
	}
	out.Item = item
	// Project the receipt without changing queue policy, phase or revision.
	if out.Item.Error == "" {
		out.Item.Error = out.mergeAttention
	}
	out.Queue, _, err = s.d.Store.GetWorkQueue(ctx, item.ProjectID)
	return out, err
}

// Message can only guide the existing lead. The receipt is mandatory. Caller,
// target, publishing scope and launch settings cannot be supplied by the tool.
func (s *Service) Message(ctx context.Context, id string, caller domain.SessionID, requestID, message, delivery string) (domain.CoordinationWork, error) {
	if !domain.ValidCoordinationRequestID(requestID) || strings.TrimSpace(message) == "" || len(message) > 2048 || (delivery != "steer" && delivery != "queue") {
		return domain.CoordinationWork{}, apierr.Invalid("WORK_QUEUE_MESSAGE", "Provide a stable requestId, a message up to 2048 bytes, and delivery steer or queue", nil)
	}
	item, err := s.supervisionItem(ctx, id, caller, true)
	if err != nil {
		return domain.CoordinationWork{}, err
	}
	// Attribute this request and its result to the authorized
	// caller. The persisted item keeps the owner of the original spawn.
	item.OrchestratorID = caller
	work, err := s.d.Runtime.Message(ctx, item, requestID, message, delivery)
	if err == nil {
		s.WakeProject(item.ProjectID)
	}
	return work, err
}

// Inspect returns the existing lead and bounded receipts without resuming it.
func (r SessionRuntime) Inspect(ctx context.Context, item domain.WorkQueueItem) (Inspection, error) {
	out := Inspection{Item: item, Requests: []domain.CoordinationWork{}}
	if item.LeadSessionID != "" {
		lead, err := r.Sessions.Get(ctx, item.LeadSessionID)
		if err != nil {
			return out, err
		}
		out.Lead = &lead
		if item.Settings.WorkflowRef != "" && item.Phase == "running" && item.Settings.AutoMerge {
			task, found, err := r.Store.GetTaskWorkflow(ctx, item.LeadSessionID)
			if err != nil {
				return out, err
			}
			if found && (task.WaitReason == workflow.MergeUnconfirmed || task.WaitReason == workflow.MergeIntervention) {
				out.mergeAttention = task.WaitReason + ". " + task.NextAction
			}
		}
		if len(lead.PRs) > 0 {
			out.Reviews, err = r.Store.ListCurrentHeadReviewRunsForSession(ctx, item.LeadSessionID)
			if err != nil {
				return out, err
			}
		}
	}
	requests, err := r.Store.ListWorkQueueOwnedRequests(ctx, item.ID)
	if err != nil {
		return out, err
	}
	if len(requests) > 100 {
		requests = requests[len(requests)-100:]
	}
	rows, err := r.Store.ListSessions(ctx, item.ProjectID)
	if err != nil {
		return out, err
	}
	owned := map[domain.SessionID]bool{item.LeadSessionID: true}
	for _, row := range rows {
		if row.ProjectID == item.ProjectID && row.TaskParentID == item.LeadSessionID {
			owned[row.ID] = true
		}
	}
	for _, request := range requests {
		request, err = r.Coordination.Get(ctx, request.ID)
		if err != nil {
			return out, err
		}
		request.ResultExcerpt = domain.BoundCoordinationText(request.ResultExcerpt, 4096)
		if !owned[request.TargetSessionID] {
			request.Artifacts = nil
		}
		out.Requests = append(out.Requests, request)
	}
	return out, nil
}

// Message reserves one exact corrective request and its result receipt.
func (r SessionRuntime) Message(ctx context.Context, item domain.WorkQueueItem, requestID, message, delivery string) (domain.CoordinationWork, error) {
	hash := sha256.Sum256([]byte(requestID))
	id := "queue-followup-" + item.ID + "-" + hex.EncodeToString(hash[:12])
	if saved, found, err := r.Work(ctx, id); err != nil {
		return saved, err
	} else if found {
		// Include the human-facing request in the hash even after an upgrade.
		var input coordination.Input
		if saved.CallerSessionID != item.OrchestratorID || json.Unmarshal([]byte(saved.PayloadJSON), &input) != nil || input.NotificationPolicy != "on-completion" || input.TargetSessionID != item.LeadSessionID || !strings.HasSuffix(input.Message, "\n\nFollow-up:\n"+message) || input.Operation != map[string]string{"queue": "send", "steer": "steer"}[delivery] {
			return saved, apierr.Conflict("WORK_QUEUE_MESSAGE_REUSED", "This requestId already describes different work", nil)
		}
		return saved, nil
	}
	operation := "send"
	if delivery == "steer" {
		operation = "steer"
	}
	metadata := queueFollowupMetadata(item, id, message)
	metadata.Sender = &domain.MessageIdentity{Kind: "session", SessionID: item.OrchestratorID}
	return r.Coordination.Submit(ctx, coordination.Input{ProducerMetadata: metadata, RequestID: id, CallerSessionID: item.OrchestratorID,
		NotificationPolicy: "on-completion", Operation: operation, TargetSessionID: item.LeadSessionID,
		Message: domain.WorkQueueWorkflowInstructions(item) + "\n\nFollow-up:\n" + message})
}

// Progress classifies only durable turn/PR facts; uncertain ownership stays unknown.
func (r SessionRuntime) Progress(ctx context.Context, item domain.WorkQueueItem) (Progress, error) {
	return (&leadChecks{SessionRuntime: r}).Progress(ctx, item)
}

func (r *leadChecks) Progress(ctx context.Context, item domain.WorkQueueItem) (Progress, error) {
	return r.progress(ctx, item, "")
}

func (r *leadChecks) progress(ctx context.Context, item domain.WorkQueueItem, dispatching string) (Progress, error) {
	unknown := Progress{State: "unknown"}
	if store, ok := r.Store.(interface {
		CooperativePauseActive(context.Context, domain.SessionID) (bool, error)
	}); ok {
		held, err := store.CooperativePauseActive(ctx, item.LeadSessionID)
		if held && err == nil && dispatching != "" {
			return unknown, coordination.ErrDeliveryDeferred
		}
		if err != nil || held {
			return unknown, err
		}
	}
	task, err := r.leadSession(ctx, item.LeadSessionID)
	if err != nil {
		return unknown, err
	}
	plan := planSupervision(task, r.CIRetryDecision != nil, r.WorkflowConflicts)
	if plan.Result.State != "" {
		return plan.Result, nil
	}
	if len(task.PRs) > 0 && (item.Settings.AutoReview || task.AutoReviewEnabled) {
		runs, err := r.currentReviews(ctx)
		if err != nil {
			return unknown, err
		}
		plan = plan.WithReviews(item, task, runs)
		if plan.Result.State != "" {
			return plan.Result, nil
		}
	}
	var blocker string
	if plan.FeedbackPending {
		if domain.NormalizeSessionMode(task.Mode) != domain.SessionModeChat {
			blocker = unsupportedReviewFeedbackReason
		} else {
			blocker, err = r.reviewFeedbackBlocker(ctx, task)
			if err != nil {
				return unknown, err
			}
		}
	}
	if blocker == "" && plan.Reason == "" {
		for _, pr := range plan.managedFailures {
			decision, err := r.CIRetryDecision(ctx, pr)
			if err != nil {
				return unknown, err
			}
			if decision != "" {
				plan.decision = decision
				plan.Reason = fmt.Sprintf("%sPR #%d still fails after the remaining checks finished. The lead already received the failure. Decide if a retry is now permitted and useful.", workflowAttentionPrefix, pr.Number)
				break
			}
		}
	}
	plan = plan.WithFeedback(blocker)
	if plan.Result.State != "" {
		return plan.Result, nil
	}
	root, found, err := r.Work(ctx, domain.WorkQueueLeadRequestID(item.ID))
	if err != nil || !plan.RootFinished(found, root.Phase) {
		return unknown, err
	}
	requests, err := r.Store.ListWorkQueueOwnedRequests(ctx, item.ID)
	if err != nil {
		return unknown, err
	}
	// At delivery, the corrective input itself is pending. All other work
	// must still be settled, including new human prompts and child requests.
	if dispatching != "" {
		requests = slices.DeleteFunc(slices.Clone(requests), func(w domain.CoordinationWork) bool {
			return w.ID == dispatching && (w.Phase == "pending" || w.Phase == "dispatching")
		})
	}
	work, err := r.checkOwnedWork(ctx, item, requests)
	if err != nil {
		return unknown, err
	}
	if !work.Settlement().OK() {
		return plan.Attention(item, task, false, domain.ConversationTurn{}, nil), nil
	}
	var turn domain.ConversationTurn
	if domain.NormalizeSessionMode(task.Mode) == domain.SessionModeChat {
		conversation, err := r.Store.ConversationForSession(ctx, item.LeadSessionID)
		if err != nil {
			return unknown, err
		}
		turn, err = r.Store.LatestConversationTurn(ctx, conversation.ID)
		if err != nil {
			return unknown, err
		}
	}
	if len(task.PRs) == 0 && item.Settings.TaskType.WithDefault() == domain.TaskImplementation && item.Settings.WorkflowRef != "" {
		if root.Operation != "spawn" || root.TargetSessionID != task.ID {
			return unknown, nil
		}
		if root.Outcome != "completed" {
			// Retry and human Chat continuations both leave the opening
			// receipt interrupted. A queue restart alone proves neither.
			if item.ResumeGeneration == 0 {
				return unknown, nil
			}
			if retry, ok := completedQueueRetry(item, task.Mode, requests); ok {
				return missingPRProgress(item, task, retry, turn, requests), nil
			}
			if !item.DispatchAccepted || turn.State != domain.TurnStateCompleted || turn.ID == root.TargetTurnID {
				return unknown, nil
			}
			continued, err := humanContinuedRoot(ctx, r.Store, item, root, domain.WorkQueuePause{})
			if err != nil || !continued {
				return unknown, err
			}
		}
		return missingPRProgress(item, task, root, turn, requests), nil
	}
	progress := plan.Attention(item, task, true, turn, requests)
	if progress.State != "needs_attention" || item.OrchestratorID == "" {
		return progress, nil
	}
	supervisor, err := r.Store.WorkQueueSupervisor(ctx, item.ID)
	if err != nil || supervisor == "" {
		return unknown, err
	}
	progress.Supervisor = supervisor
	if supervisor != item.OrchestratorID {
		// The same unresolved problem needs a new delivery after replacement.
		// Preserve existing request IDs for the original orchestrator.
		hash := sha256.Sum256([]byte(progress.Boundary + "\n" + string(supervisor)))
		progress.Boundary = hex.EncodeToString(hash[:12])
	}
	return progress, nil
}

// Supervision separates the idle/PR and review gates from the durable
// notice boundary. A nonempty Result ends evaluation without further reads.
type Supervision struct {
	Result          Progress
	Reason          string
	FeedbackPending bool
	managedFailures []domain.PRFacts
	decision        string
}

func PlanSupervision(task domain.Session) Supervision {
	return planSupervision(task, false, false)
}

func planSupervision(task domain.Session, managedCI, managedConflicts bool) Supervision {
	unknown := Progress{State: "unknown"}
	if task.IsTerminated || task.TaskAgentLocked || task.TaskAgentArchived || task.Metadata.ConversationCheckpointUnsettled || task.StatusReadiness == "checking" || task.StatusReadiness == "unavailable" {
		return Supervision{Result: unknown}
	}
	if task.Activity.State == domain.ActivityExited || task.Activity.State == domain.ActivityBlocked || task.Activity.State == domain.ActivityWaitingInput {
		return Supervision{Result: unknown}
	}
	if task.Activity.State == domain.ActivityActive {
		return Supervision{Result: Progress{State: "active"}}
	}
	if task.Activity.State != domain.ActivityIdle {
		return Supervision{Result: unknown}
	}
	if !task.TaskType.Eligibility().ImplementationReview {
		return Supervision{Result: unknown}
	}
	plan := Supervision{Reason: missingPRAttention}
	if len(task.PRs) > 0 {
		plan.Reason = ""
		for _, pr := range task.PRs {
			if pr.Merged {
				continue
			}
			hasFeedback := !pr.Closed && (pr.Review == domain.ReviewChangesRequest || pr.ReviewComments)
			if hasFeedback && domain.NormalizeSessionMode(task.Mode) != domain.SessionModeChat {
				return Supervision{Result: Progress{State: "manual_intervention", Reason: unsupportedReviewFeedbackReason}}
			}
			plan.FeedbackPending = plan.FeedbackPending || hasFeedback
			switch {
			case pr.Closed:
				plan.Reason = workflowAttentionPrefix + "the pull request was closed without merging."
			case pr.Draft:
				plan.Reason = workflowAttentionPrefix + "the pull request is still a draft."
			case pr.CI == domain.CIFailing && !managedCI:
				plan.Reason = workflowAttentionPrefix + "CI is failing and the worker is idle."
			case pr.Mergeability == domain.MergeConflicting && !managedConflicts:
				plan.Reason = workflowAttentionPrefix + "the pull request has merge conflicts."
			case pr.CI == domain.CIFailing:
				plan.managedFailures = append(plan.managedFailures, pr)
			}
			if plan.Reason != "" {
				plan.decision = workflow.Identity(pr.URL, pr.HeadSHA, plan.Reason)
				break
			}
		}
	}
	return plan
}

func (plan Supervision) WithReviews(item domain.WorkQueueItem, task domain.Session, runs []domain.CurrentHeadReviewRun) Supervision {
	if plan.Result.State != "" {
		return plan
	}
	selected := item.Settings.PrimaryReviewer(task.SessionRecord)
	reviewRunning := false
	for _, run := range runs {
		if selected != "" && run.Harness != selected {
			continue
		}
		if run.Status == domain.ReviewRunRunning {
			reviewRunning = true
		}
		if plan.Reason == "" && run.Verdict == domain.VerdictChangesRequested {
			plan.FeedbackPending = true
		}
		if run.Status == domain.ReviewRunCancelled || run.Status == domain.ReviewRunFailed && (run.FailedAutoRuns >= domain.AutoReviewFailedRetryLimit || run.AutoRetryBlocked) {
			return Supervision{Result: Progress{State: "manual_intervention", Reason: manualInterventionPrefix + "automatic review could not complete and automatic retries have stopped. A person must repair or retry the review; agents must not diagnose application failures."}}
		}
	}
	if reviewRunning {
		return Supervision{Result: Progress{State: "active"}}
	}

	return plan
}

// Pending feedback is delivered through SCM. Only an independent reason
// should generate a notice after the lead and owned work settle.
func (plan Supervision) WithFeedback(blocker string) Supervision {
	if plan.Result.State != "" {
		return plan
	}
	if blocker != "" {
		plan.Result = Progress{State: "manual_intervention", Reason: blocker}
	} else if plan.Reason == "" {
		plan.Result = Progress{State: "waiting"}
	}
	return plan
}

func (plan Supervision) RootFinished(found bool, phase string) bool {
	return plan.Result.State == "" && found && phase == "finished"
}

func (plan Supervision) Attention(item domain.WorkQueueItem, task domain.Session, settled bool, turn domain.ConversationTurn, requests []domain.CoordinationWork) Progress {
	if plan.Result.State != "" {
		return plan.Result
	}
	if !settled {
		return Progress{State: "active"}
	}
	var boundaries []string
	if domain.NormalizeSessionMode(task.Mode) == domain.SessionModeChat {
		if !turn.State.Terminal() {
			return Progress{State: "active"}
		}
		if turn.State == domain.TurnStateRecovered || turn.State == domain.TurnStateInterrupted || turn.State == domain.TurnStateCancelled {
			return Progress{State: "unknown"}
		}
		boundaries = append(boundaries, "lead-turn:"+turn.ID+":"+string(turn.State))
	}
	// An unrelated turn, review or timestamp cannot make the same PR
	// decision actionable again. Missing-PR notices still track ended work.
	if plan.decision != "" {
		return Progress{State: "needs_attention", Boundary: workflow.Identity(item.Attempt, item.PRCycle, plan.decision)[:24], Reason: plan.Reason}
	}
	for _, work := range requests {
		boundaries = append(boundaries, work.ID+":"+work.TargetTurnID+":"+work.Phase+":"+work.Outcome)
	}
	sort.Strings(boundaries)
	hash := sha256.Sum256([]byte(item.Attempt + "\n" + strings.Join(boundaries, "\n")))
	return Progress{State: "needs_attention", Boundary: hex.EncodeToString(hash[:12]), Reason: plan.Reason}
}

// NotifyAttention saves one idempotent, queue-fenced orchestrator input per boundary.
func (r SessionRuntime) NotifyAttention(ctx context.Context, item domain.WorkQueueItem, progress Progress) error {
	if item.Settings.TaskType.WithDefault() == domain.TaskImplementation || item.Settings.WorkflowRef != "" {
		return ErrNoticeNotScheduled
	}
	return r.notifyAttention(ctx, item, progress)
}
func (r SessionRuntime) notifyAttention(ctx context.Context, item domain.WorkQueueItem, progress Progress) error {
	if progress.State == "manual_intervention" || strings.HasPrefix(progress.Reason, manualInterventionPrefix) {
		return fmt.Errorf("application failures require human intervention, not an orchestrator message")
	}
	supervisor := progress.recipient(item)
	boundary, saved, found, err := r.attentionRequest(ctx, item, progress.Boundary)
	if err != nil {
		return err
	}
	if found {
		if saved.TargetSessionID != supervisor {
			return fmt.Errorf("saved attention notice does not belong to this orchestrator")
		}
		if saved.Phase == "pending" || saved.Phase == "dispatching" {
			return errRecoveryPending
		}
		return nil
	}
	progress.Boundary = boundary
	id := attentionID(item.ID, boundary)
	command, err := r.cliCommand()
	if err != nil {
		return err
	}
	message := fmt.Sprintf(`[AO queue decision] Item %s, lead %s
%s
%s work-queue inspect %s --summary
Respect human restrictions and Stop/cancel. Ask the human once about unclear authority, closed PRs or permanent blockers. Leave application retries to the daemon. If the item still needs an authorized step, guide only this lead:
%s work-queue message %s --request-id followup-%s --message '<next step>' --delivery queue
No polling or replacement leads.`, item.ID, item.LeadSessionID, progress.Reason, command, item.ID, command, item.ID, progress.Boundary)
	_, err = r.Coordination.TrackQueueInput(ctx, id, supervisor, message, queueFollowupMetadata(item, id, progress.Reason))
	if err != nil {
		return err
	}
	// Reserving an asynchronous input does not prove the orchestrator received it.
	return errRecoveryPending
}

func attentionID(item, boundary string) string {
	return "queue-attention-" + item + "-" + boundary
}

// Share the legacy notice fallback between scheduling and receipt lookup.
// An informational feedback message cannot satisfy an actionable notice.
func (r SessionRuntime) attentionRequest(ctx context.Context, item domain.WorkQueueItem, boundary string) (string, domain.CoordinationWork, bool, error) {
	originalID := attentionID(item.ID, boundary)
	for {
		id := attentionID(item.ID, boundary)
		saved, found, err := r.Work(ctx, id)
		if err != nil || !found {
			return boundary, saved, found, err
		}
		if saved.ID != id || saved.CallerSessionID != saved.TargetSessionID || saved.TargetSessionID == "" || saved.Operation != "send" {
			return boundary, saved, false, fmt.Errorf("saved attention notice does not belong to this orchestrator")
		}
		if saved.Phase == "finished" && (saved.Outcome == "failed" || saved.Outcome == "delivery_unknown") {
			return boundary, saved, false, fmt.Errorf("attention request %s %s: %s", saved.ID, saved.Outcome, domain.BoundCoordinationText(saved.ErrorMessage, 700))
		}
		if id != originalID || !legacyReviewNotice(saved) {
			return boundary, saved, true, nil
		}
		hash := sha256.Sum256([]byte("actionable:" + originalID))
		boundary = hex.EncodeToString(hash[:12])
	}
}

func legacyReviewNotice(saved domain.CoordinationWork) bool {
	var input coordination.Input
	return saved.WakeState == "unavailable" && json.Unmarshal([]byte(saved.PayloadJSON), &input) == nil &&
		strings.HasPrefix(input.Message, "[AO project work queue: review feedback — NO ACTION NEEDED]\n")
}

// reviewFeedbackBlocker checks whether outstanding feedback needs human intervention.
func (r SessionRuntime) reviewFeedbackBlocker(ctx context.Context, task domain.Session) (string, error) {
	observed := false
	for _, facts := range task.PRs {
		if facts.Closed || facts.Merged {
			continue
		}
		pr, found, err := r.Store.GetPR(ctx, facts.URL)
		if err != nil {
			return "", err
		}
		if !found {
			return "", errRecoveryPending
		}
		comments, err := r.Store.ListPRComments(ctx, facts.URL)
		if err != nil {
			return "", err
		}
		reviews, err := r.Store.ListPRReviews(ctx, facts.URL)
		if err != nil {
			return "", err
		}
		items, excluded := domain.StoredReviewFeedback(pr.Author, pr.Review, comments, reviews)
		if excluded {
			return manualInterventionPrefix + "automatic review feedback delivery is disabled for outstanding findings. A person must address the feedback or explicitly enable delivery; do not message or restart the lead automatically.", nil
		}
		raw, err := r.Store.GetPRLastNudgeSignature(ctx, facts.URL)
		if err != nil {
			return "", err
		}
		var saved struct {
			Feedback domain.ReviewFeedbackDeliveryState `json:"feedback"`
		}
		if raw != "" {
			if err := json.Unmarshal([]byte(raw), &saved); err != nil {
				return "", fmt.Errorf("read review feedback delivery state: %w", err)
			}
		}
		if blocker := saved.Feedback.Blocker(items); blocker != "" {
			return manualInterventionPrefix + "review feedback delivery could not be confirmed or was refused. A person must reconcile the saved delivery and outstanding findings; do not resend under a new handle or restart the lead. " + blocker, nil
		}
		observed = observed || len(items) > 0
	}
	// A native result may precede the complete provider snapshot. Until findings
	// arrive, the delivery policy is unknown.
	if !observed {
		return "", errRecoveryPending
	}
	return "", nil
}

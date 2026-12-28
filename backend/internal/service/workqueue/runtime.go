package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
)

// Runtime delegates all process and requested-turn work to existing services.
type Runtime interface {
	itemChecks
	NotifyQueueState(context.Context, domain.WorkQueueStateNotice) error
	Capture(context.Context, domain.WorkQueueItem, int64) error
	Orchestrator(context.Context, domain.ProjectID) (domain.SessionID, error)
	NotifyStarted(context.Context, domain.WorkQueueItem) error
	Launch(context.Context, domain.WorkQueueItem) (domain.CoordinationWork, error)
	Work(context.Context, string) (domain.CoordinationWork, bool, error)
	Starting(context.Context, domain.WorkQueueItem) (bool, error)
	Lead(context.Context, string) (domain.SessionRecord, bool, error)
	Stop(context.Context, domain.WorkQueueItem, int64) error
	Resume(context.Context, domain.WorkQueueItem, int64) error
	Merge(context.Context, domain.WorkQueueItem, int64) error
	Cancel(context.Context, string) error
	Inspect(context.Context, domain.WorkQueueItem) (Inspection, error)
	Message(context.Context, domain.WorkQueueItem, string, string, string) (domain.CoordinationWork, error)
	NotifyAttention(context.Context, domain.WorkQueueItem, Progress) error
}

type humanContinuationStore interface {
	HasWorkQueueHumanContinuation(context.Context, domain.SessionID, string, time.Time) (bool, error)
}

type runtimeStore interface {
	humanContinuationStore
	WithPRFeedbackSnapshot(context.Context, func(context.Context) error) error
	WorkQueueRestorationContext(context.Context, domain.WorkQueueItem) (context.Context, error)
	ValidateWorkQueueRestoration(context.Context) error
	GetTaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, bool, error)
	ListLatestTaskHoldMembers(context.Context, domain.SessionID) ([]domain.TaskStoppedMember, error)
	ListPRComments(context.Context, string) ([]domain.PullRequestComment, error)
	ListPRReviews(context.Context, string) ([]domain.PullRequestReview, error)
	GetPRLastNudgeSignature(context.Context, string) (string, error)
	GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
	GetWorkQueue(context.Context, domain.ProjectID) (domain.ProjectWorkQueue, bool, error)
	GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error)
	GetPR(context.Context, string) (domain.PullRequest, bool, error)
	GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error)
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	GetSessionByClientRequestID(context.Context, string) (domain.SessionRecord, bool, error)
	ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error)
	ListWorkQueueOwnedRequests(context.Context, string) ([]domain.CoordinationWork, error)
	WorkQueueContinuation(context.Context, string) (string, bool, error)
	ListCurrentHeadReviewRunsForSession(context.Context, domain.SessionID) ([]domain.CurrentHeadReviewRun, error)
	CancelWorkQueueRequests(context.Context, string, time.Time) error
	SaveWorkQueuePause(context.Context, string, int64, domain.WorkQueuePause) error
	GetWorkQueuePause(context.Context, string) (domain.WorkQueuePause, bool, error)
	ClearWorkQueuePause(context.Context, string) error
	MarkWorkQueuePauseStopped(context.Context, string, int64) error
	MarkWorkQueuePauseResuming(context.Context, string, int64) error
	ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
	LatestVisibleUserTurnSettled(context.Context, string, domain.SessionID) (bool, error)
	HasConversationTurns(context.Context, string) (bool, error)
	LatestConversationTurn(context.Context, string) (domain.ConversationTurn, error)
	ListInterruptedSessions(context.Context, []domain.SessionID) (map[domain.SessionID]bool, error)
}

type queueSessions interface {
	SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error)
	StopAgents(context.Context, sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error)
	ResumeAgent(context.Context, domain.SessionID) (sessionsvc.ResumeAgentOutcome, error)
	Get(context.Context, domain.SessionID) (domain.Session, error)
}

var errRecoveryPending = errors.New("session recovery is still checking controller ownership")

// SessionRuntime reuses the ordinary task, review and deterministic-work APIs.
type SessionRuntime struct {
	FeedbackReady func(context.Context, domain.SessionID, string) (bool, error)
	Merger        interface {
		Merge(context.Context, prsvc.MergeRequest) (prsvc.MergeResult, error)
	}
	CLIPath      string
	Reviews      reviewsvc.Manager
	Sessions     queueSessions
	Coordination *coordination.Service
	Store        runtimeStore
}

// Orchestrator resolves the ordinary project orchestrator.
func (r SessionRuntime) Orchestrator(ctx context.Context, p domain.ProjectID) (domain.SessionID, error) {
	v, err := r.Sessions.SpawnOrchestrator(ctx, p, false, "", "")
	if err == nil && v.StatusReadiness == "checking" {
		return "", errRecoveryPending
	}
	if err == nil && v.Activity.State == domain.ActivityExited && v.HibernatedAt == nil && !v.IsTerminated {
		resumed, resumeErr := r.Sessions.ResumeAgent(ctx, v.ID)
		return resumed.Session.ID, resumeErr
	}
	return v.ID, err
}

// NotifyStarted records an informational receipt independently of task execution.
// Its identity is per item, so resume/recovery never re-announces the same lead.
func (r SessionRuntime) NotifyStarted(ctx context.Context, i domain.WorkQueueItem) error {
	id := "queue-started-" + i.ID
	if _, found, err := r.Work(ctx, id); err != nil || found {
		return err
	}
	message := fmt.Sprintf("NO ACTION NEEDED — The daemon started work queue item %s (%s). Lead: ao://sessions/%s/%s. The saved prompt and agent settings were applied automatically. This is an FYI; do not send startup instructions, run a launch command, or spawn another lead. The daemon owns queue progress and will report decisions or blockers separately. Existing queue stop, pause and cancellation controls still apply.", i.ID, compactNoticeName(i.Title), url.PathEscape(string(i.ProjectID)), url.PathEscape(string(i.LeadSessionID)))
	metadata := queueMessageMetadata(i, domain.MessageIntentProgress, id)
	metadata.Workflow.State = "started"
	metadata.Workflow.Reason = "The daemon started the saved task with its saved prompt and agent settings. No action is needed."
	_, err := r.Coordination.TrackQueueInput(ctx, id, i.OrchestratorID, message, metadata)
	return err
}

func (r SessionRuntime) cliCommand() (string, error) {
	executable := r.CLIPath
	if executable == "" {
		var err error
		executable, err = os.Executable()
		if err != nil {
			return "", err
		}
	}
	command := "'" + strings.ReplaceAll(executable, "'", `'"'"'`) + "'"
	if runtime.GOOS == "windows" {
		command = "& '" + strings.ReplaceAll(executable, "'", "''") + "'"
	}
	return command, nil
}

// Launch starts the saved assignment with a stable lead identity.
func (r SessionRuntime) Launch(ctx context.Context, i domain.WorkQueueItem) (domain.CoordinationWork, error) {
	return r.launch(ctx, i, i.Settings.WorkflowRef != "")
}

// Provision records the same assignment and binds the lead without sending it.
func (r SessionRuntime) Provision(ctx context.Context, i domain.WorkQueueItem) (domain.CoordinationWork, error) {
	return r.launch(ctx, i, true)
}
func (r SessionRuntime) launch(ctx context.Context, i domain.WorkQueueItem, deferred bool) (domain.CoordinationWork, error) {
	if i.Settings.WorkflowRef != "" {
		current, found, err := r.Store.GetWorkQueueItem(ctx, i.ID)
		if err != nil {
			return domain.CoordinationWork{}, err
		}
		if !found || current.Draft || current.CancelRequested || current.Revision != i.Revision ||
			current.ProjectID != i.ProjectID || current.OrchestratorID != i.OrchestratorID ||
			current.Prompt != i.Prompt || !slices.Equal(current.Attachments, i.Attachments) ||
			current.Settings.AutoMerge != i.Settings.AutoMerge || current.Settings.WorkflowRef != i.Settings.WorkflowRef ||
			current.Settings.WorkflowSnapshot != i.Settings.WorkflowSnapshot {
			return domain.CoordinationWork{}, domain.ErrWorkQueueConflict
		}
		i = current
		store, ok := r.Store.(interface {
			WorkflowGraph(context.Context, string) (string, error)
		})
		if !ok {
			return domain.CoordinationWork{}, domain.ErrWorkQueueConflict
		}
		raw, err := store.WorkflowGraph(ctx, i.Settings.WorkflowSnapshot)
		if err != nil {
			return domain.CoordinationWork{}, err
		}
		plan, err := workflow.PinnedImplementation(raw, i.Settings.WorkflowSnapshot, i.Settings.WorkflowRef, true, i.Settings.AutoMerge)
		if err != nil {
			return domain.CoordinationWork{}, err
		}
		if err = plan.CheckAssignment(i.Prompt, workflow.QueueFileCount(i.Attachments)); err != nil {
			return domain.CoordinationWork{}, err
		}
	}
	if held, err := budgetBlocked(ctx, r.Store, i.ID); err != nil {
		return domain.CoordinationWork{}, err
	} else if held {
		return domain.CoordinationWork{}, errRecoveryPending
	}
	if err := i.Settings.TaskType.ValidateCreation(); err != nil {
		return domain.CoordinationWork{}, err
	}
	if err := i.Settings.TaskType.ValidateAutomation(i.Settings.AutoReview, i.Settings.AutoMerge, false, false); err != nil {
		return domain.CoordinationWork{}, err
	}
	if saved, found, err := r.Work(ctx, domain.WorkQueueLeadRequestID(i.ID)); err != nil {
		return saved, err
	} else if found {
		var input coordination.Input
		if saved.CallerSessionID != i.OrchestratorID || saved.Operation != "spawn" || json.Unmarshal([]byte(saved.PayloadJSON), &input) != nil || input.NotificationPolicy != "on-completion" || input.Spawn == nil || input.Spawn.ProjectID != i.ProjectID || input.Spawn.QueueGroupID != i.TaskGroupID {
			return saved, fmt.Errorf("saved queue launch does not belong to this orchestrator/project or group")
		}
		if deferred && saved.Phase == "pending" && saved.TargetSessionID == "" {
			if err := r.Coordination.ProvisionLead(ctx, i.ID); err != nil {
				return saved, err
			}
		}
		return saved, nil
	}
	name := i.Title
	if name == "" {
		name = strings.Split(strings.TrimSpace(i.Prompt), "\n")[0]
		name = domain.BoundCoordinationText(name, 90)
	}
	settings := i.Settings
	// The saved preference survives lead changes. Only apply it to a
	// compatible worker, leaving the item and reviewer settings untouched.
	settings.UseMemories = settings.UseMemories && settings.Lead.Harness.SupportsAOMemories()
	if settings.Review != nil {
		review := *settings.Review
		review.Reviewer = &settings.Reviewer
		settings.Review = &review
	}
	// Keep the user's saved workflow in the durable task message as well as
	// the standing prompt. Approval checks need the publishing authority in
	// task context; standing instructions alone can leave a queued change
	// blocked as an apparently unauthorized push.
	prompt := i.Prompt + "\n\n" + domain.WorkQueueWorkflowInstructions(i)
	if len(i.Attachments) > 0 {
		prompt += "\n\nAttached files (read these files in the workspace for context):"
		for index, a := range i.Attachments {
			prompt += fmt.Sprintf("\n- .ao/attachments/attachment-%d%s", index+1, filepath.Ext(a.Path))
		}
	}
	submit := r.Coordination.Submit
	if deferred {
		submit = r.Coordination.Provision
	}
	workflowItem := ""
	if settings.WorkflowRef != "" {
		workflowItem = i.ID
	}
	return submit(ctx, coordination.Input{ProducerMetadata: queueMessageMetadata(i, domain.MessageIntentTaskStartRequest, domain.WorkQueueLeadRequestID(i.ID)), RequestID: domain.WorkQueueLeadRequestID(i.ID), CallerSessionID: i.OrchestratorID, Operation: "spawn", NotificationPolicy: "on-completion", Spawn: &coordination.SpawnSpec{WorkflowRef: settings.WorkflowRef, WorkflowSnapshot: settings.WorkflowSnapshot, WorkflowItem: workflowItem, UseMemories: &settings.UseMemories, Review: settings.Review, RequestedOutput: settings.RequestedOutput, TaskType: settings.TaskType.WithDefault(), QueueGroupID: i.TaskGroupID, MaxCostUSD: settings.MaxCostUSD,
		ProjectID: i.ProjectID, Kind: domain.KindWorker, Harness: settings.Lead.Harness, Mode: settings.Mode, ApprovalMode: settings.Lead.AgentConfig.Permissions,
		Prompt: prompt, Model: settings.Lead.AgentConfig.Model, Effort: settings.Lead.AgentConfig.Effort, AgentMode: settings.Lead.AgentConfig.Mode, EffortOverride: true, AgentConfigResolved: true,
		ReviewerOverride: &settings.Reviewer, AutoReviewOverride: &settings.AutoReview, DeferInitialPrompt: true, DisplayName: name, DisplayNameExplicit: true,
	}})
}

// Work reads a durable requested-turn receipt.
func (r SessionRuntime) Work(ctx context.Context, id string) (domain.CoordinationWork, bool, error) {
	return r.Store.GetCoordinationWork(ctx, id)
}

// Lead finds an existing lead before considering a replacement.
func (r SessionRuntime) Lead(ctx context.Context, item string) (domain.SessionRecord, bool, error) {
	return r.Store.GetSessionByClientRequestID(ctx, domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(item)))
}

// Capture saves the controllers owned before a stop or daemon detach.
func (r SessionRuntime) Capture(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	snapshot, found, err := r.Store.GetWorkQueuePause(ctx, i.ID)
	if err != nil {
		return err
	}
	if !found || snapshot.Generation != generation {
		snapshot = domain.WorkQueuePause{Generation: generation, CapturedAt: time.Now().UTC()}
		rows, err := r.Store.ListSessions(ctx, i.ProjectID)
		if err != nil {
			return err
		}
		for _, rec := range rows {
			if rec.ID != i.LeadSessionID && rec.TaskParentID != i.LeadSessionID {
				continue
			}
			if rec.IsTerminated || rec.TaskAgentLocked || rec.TaskAgentArchived || rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil {
				continue
			}
			snapshot.Agents = append(snapshot.Agents, rec.ID)
			active := rec.Activity.State == domain.ActivityActive || rec.Activity.State == domain.ActivityBlocked || rec.Activity.State == domain.ActivityWaitingInput || rec.Metadata.ConversationCheckpointUnsettled
			if !active && domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat {
				conv, err := r.Store.ConversationForSession(ctx, rec.ID)
				if err != nil && !errors.Is(err, domain.ErrNoConversation) {
					return err
				}
				if err == nil {
					settled, err := r.Store.LatestVisibleUserTurnSettled(ctx, conv.ID, rec.ID)
					if err != nil {
						return err
					}
					active = !settled
				}
			}
			if active {
				snapshot.Active = append(snapshot.Active, rec.ID)
			}
		}
		runs, err := r.Store.ListCurrentHeadReviewRunsForSession(ctx, i.LeadSessionID)
		if err != nil {
			return err
		}
		for _, run := range runs {
			if run.Status == domain.ReviewRunRunning {
				snapshot.Reviewer = true
			}
		}
		if err := r.Store.SaveWorkQueuePause(ctx, i.ID, generation, snapshot); err != nil {
			return err
		}
	}
	return nil
}

// Stop captures ownership before stopping the ordinary task and reviewer.
func (r SessionRuntime) Stop(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	if err := r.Capture(ctx, i, generation); err != nil {
		return err
	}
	out, err := r.Sessions.StopAgents(ctx, sessionsvc.StopAgentsRequest{Scope: "task", SessionID: i.LeadSessionID})
	if err != nil {
		return err
	}
	for _, a := range out.Agents {
		if a.State == "failed" {
			return fmt.Errorf("%s: %s", a.SessionID, a.Error)
		}
	}
	return r.Store.MarkWorkQueuePauseStopped(ctx, i.ID, generation)
}

// Resume restores only captured controllers and interrupted assignments.
func (r SessionRuntime) Resume(ctx context.Context, i domain.WorkQueueItem, generation int64) (err error) {
	if held, err := budgetBlocked(ctx, r.Store, i.ID); err != nil {
		return err
	} else if held {
		return errRecoveryPending
	}
	current, found, err := r.Store.GetWorkQueueItem(ctx, i.ID)
	if err != nil {
		return err
	}
	if found {
		if i.State == "completed" && strings.HasPrefix(current.Error, manualInterventionPrefix) {
			return domain.ErrWorkQueueConflict
		}
		ctx, err = r.Store.WorkQueueRestorationContext(ctx, current)
		if err != nil {
			return err
		}
		// Service adapters may map admission conflicts to API errors. Preserve
		// queue conflict semantics so an intentional hold costs no retry budget.
		defer func() {
			if err != nil {
				if stale := r.Store.ValidateWorkQueueRestoration(ctx); stale != nil {
					err = stale
				}
			}
		}()
		i.LastTaskHoldAt, i.RootHoldOperationID = current.LastTaskHoldAt, current.RootHoldOperationID
	}
	guarded := found
	workflow, exists, err := r.Store.GetTaskWorkflow(ctx, i.LeadSessionID)
	if err != nil {
		return err
	}
	if exists && (workflow.Lifecycle == domain.TaskOnHold || workflow.Operation != nil) {
		return errRecoveryPending
	}
	snapshot, found, err := r.Store.GetWorkQueuePause(ctx, i.ID)
	if err != nil {
		return err
	}
	if snapshot.Cancelled {
		return domain.ErrWorkQueueConflict
	}
	// A task hold supersedes a queue stop. Release only makes the task active;
	// it does not authorize replaying the old interrupted inputs or controllers.
	if i.LastTaskHoldAt != nil && found && !snapshot.CapturedAt.After(*i.LastTaskHoldAt) {
		return r.Store.ClearWorkQueuePause(ctx, i.ID)
	}
	if snapshot.Stopped {
		// Invalidate shutdown before any controller can restart. Retain the
		// original owners/generation if restoration only partially succeeds.
		if err := r.Store.MarkWorkQueuePauseResuming(ctx, i.ID, snapshot.Generation); err != nil {
			return err
		}
	}
	requests, err := r.Store.ListWorkQueueOwnedRequests(ctx, i.ID)
	if err != nil {
		return err
	}
	if len(requests) > 1000 {
		return fmt.Errorf("too many requests to resume safely")
	}
	for _, w := range requests {
		if w.Outcome == "delivery_unknown" || w.WakeState == "delivery_unknown" {
			return fmt.Errorf("request %s has uncertain delivery; inspect its history and cancel the item rather than retrying unproven input", w.ID)
		}
	}
	rows, err := r.Store.ListSessions(ctx, i.ProjectID)
	if err != nil {
		return err
	}
	if !found {
		snapshot, err = r.inferResumeSnapshot(ctx, i, rows, requests)
		if err != nil {
			return err
		}
		if i.LastTaskHoldAt != nil && len(snapshot.Agents) == 0 {
			return nil
		}
	}
	if _, err = r.Orchestrator(ctx, i.ProjectID); err != nil {
		return err
	}
	if guarded {
		if err := r.Store.ValidateWorkQueueRestoration(ctx); err != nil {
			return err
		}
	}
	resume := map[domain.SessionID]bool{}
	for _, id := range snapshot.Agents {
		resume[id] = true
	}
	resumed := map[domain.SessionID]bool{}
	for _, rec := range rows {
		if !resume[rec.ID] || rec.IsTerminated || rec.TaskAgentArchived || rec.TaskAgentLocked {
			continue
		}
		live, err := r.Sessions.Get(ctx, rec.ID)
		if err != nil {
			return err
		}
		if live.StatusReadiness == "checking" {
			return errRecoveryPending
		}
		if rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil {
			if _, err = r.Sessions.ResumeAgent(ctx, rec.ID); err != nil {
				return err
			}
			resumed[rec.ID] = true
		}
	}

	// The original request stays interrupted even after its continuation is
	// saved. Keep that coverage across recovery after the pause is consumed.
	// Explicit Retry starts a new attempt and resets the generation.
	leadContinued := i.ResumeGeneration != 0
	tracked := map[domain.SessionID]bool{}
	for _, w := range requests {
		if w.Phase == "running" || w.Outcome == "completed" && w.CompletedAt != nil && !w.CompletedAt.Before(snapshot.CapturedAt) {
			tracked[w.TargetSessionID] = true
		}
		continued, err := r.Coordination.ContinueQueueWork(ctx, i.ID, generation, w)
		if err != nil {
			return err
		}
		if continued && w.TargetSessionID == i.LeadSessionID {
			leadContinued = true
		}
	}
	interrupted, err := r.Store.ListInterruptedSessions(ctx, snapshot.Active)
	if err != nil {
		return err
	}
	for _, id := range snapshot.Active {
		if !resume[id] || tracked[id] {
			continue
		}
		var rec *domain.SessionRecord
		for index := range rows {
			if rows[index].ID == id {
				rec = &rows[index]
				break
			}
		}
		if rec == nil || rec.IsTerminated || rec.TaskAgentArchived || rec.TaskAgentLocked {
			continue
		}
		if domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeTUI && !resumed[id] {
			continue
		}
		if domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat && !interrupted[id] {
			continue
		}
		hash := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d", i.ID, id, generation)))
		if _, err = r.Coordination.TrackQueueInput(ctx, "queue-resume-"+hex.EncodeToString(hash[:20]), id, "[AO work queue resumed] Continue your existing assignment from its saved state. The queue paused your previous turn. Preserve completed work and continue toward its original deliverable.", queueFollowupMetadata(i, "queue-resume-"+hex.EncodeToString(hash[:20]), "Continue the existing assignment from its saved state after the queue pause.")); err != nil {
			return err
		}
		if id == i.LeadSessionID {
			leadContinued = true
		}
	}
	root, ok, err := r.Work(ctx, domain.WorkQueueLeadRequestID(i.ID))
	if err != nil {
		return err
	}
	if !leadContinued && i.State != "completed" && i.PRCycle == 0 && ok && root.Phase == "finished" && root.Outcome != "completed" && !intentionallyHeldRoot(i, root) {
		// Restoring a controller must not replay a task the person already resumed.
		continued, err := humanContinuedRoot(ctx, r.Store, i, root, snapshot)
		if err != nil {
			return err
		}
		if !continued {
			hash := sha256.Sum256([]byte(fmt.Sprintf("%s/retry/%s/%d", i.ID, i.Attempt, generation)))
			if _, err = r.Coordination.TrackQueueInput(ctx, "queue-retry-"+hex.EncodeToString(hash[:20]), i.LeadSessionID, "[AO work queue retry] Continue the saved assignment in this task. Preserve retained work and finish the original deliverable without repeating completed work. Never diagnose Orchestrator or harness failures; persistent application failures require human intervention.", queueFollowupMetadata(i, "queue-retry-"+hex.EncodeToString(hash[:20]), "Continue the saved assignment; preserve completed work and finish the original deliverable.")); err != nil {
				return err
			}
		}
	}
	if snapshot.Reviewer && r.Reviews != nil {
		if _, err = r.Reviews.TriggerRequested(ctx, i.LeadSessionID, reviewsvc.TriggerRequest{Source: domain.ReviewTriggerManual}); err != nil {
			return err
		}
	}
	return r.Store.ClearWorkQueuePause(ctx, i.ID)
}

// Ready requires settled task, PR and current-head review evidence.
func (r SessionRuntime) Ready(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	return (&leadChecks{SessionRuntime: r}).Ready(ctx, i)
}

// MergeReady is a read-only admission check; unlike Ready it does not require
// the opted-in PRs to have merged already.
func (r SessionRuntime) MergeReady(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	return (&leadChecks{SessionRuntime: r}).MergeReady(ctx, i)
}

type itemChecks interface {
	Ready(context.Context, domain.WorkQueueItem) (bool, error)
	MergeReady(context.Context, domain.WorkQueueItem) (bool, error)
	Progress(context.Context, domain.WorkQueueItem) (Progress, error)
}

func (s *Service) itemChecks() itemChecks {
	switch r := s.d.Runtime.(type) {
	case SessionRuntime:
		return &leadChecks{SessionRuntime: r}
	case *SessionRuntime:
		return &leadChecks{SessionRuntime: *r}
	default:
		return r
	}
}

// leadChecks lives only for the read-only portion of one item reconciliation.
// Action paths (including the provider merge guard) use the original runtime.
type leadChecks struct {
	delivery *workflow.Delivery
	SessionRuntime
	task     *domain.Session
	reviews  []domain.CurrentHeadReviewRun
	reviewed bool
}

func (r *leadChecks) leadSession(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	if r.task != nil && r.task.ID == id {
		return *r.task, nil
	}
	task, err := r.Sessions.Get(ctx, id)
	if err == nil {
		r.task = &task
		r.reviewed = false
	}
	return task, err
}

func (r *leadChecks) currentReviews(ctx context.Context) ([]domain.CurrentHeadReviewRun, error) {
	if !r.reviewed {
		runs, err := r.Store.ListCurrentHeadReviewRunsForSession(ctx, r.task.ID)
		if err != nil {
			return nil, err
		}
		r.reviews, r.reviewed = runs, true
	}
	return r.reviews, nil
}

func (r *leadChecks) Ready(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	return r.ready(ctx, i, true)
}
func (r *leadChecks) MergeReady(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	return r.ready(ctx, i, false)
}

func (r *leadChecks) ready(ctx context.Context, i domain.WorkQueueItem, completing bool) (bool, error) {
	if store, ok := r.Store.(interface {
		CooperativePauseActive(context.Context, domain.SessionID) (bool, error)
	}); ok {
		held, err := store.CooperativePauseActive(ctx, i.LeadSessionID)
		if err != nil || held {
			return false, err
		}
	}
	task, err := r.leadSession(ctx, i.LeadSessionID)
	if err != nil {
		return false, err
	}
	facts := workflow.DeliveryFacts{
		Lead:       i.LeadSessionID,
		Held:       task.TaskLifecycle == domain.TaskOnHold,
		CostLimit:  task.TaskCostLimitReached,
		Checkpoint: task.Metadata.ConversationCheckpointUnsettled,
	}
	if !facts.Hold().OK() {
		return false, nil
	}
	if task.TaskType.WithDefault() == domain.TaskPlanning {
		if !completing {
			return false, nil
		}
		workflow, found, err := r.Store.GetTaskWorkflow(ctx, task.ID)
		if err != nil {
			return false, err
		}
		accepted := found && workflow.Operation == nil && workflow.CompletedAt != nil &&
			(workflow.Lifecycle == domain.TaskCompleted || workflow.Lifecycle == domain.TaskArchived && workflow.PreviousLifecycle == domain.TaskCompleted)
		if !accepted {
			return false, nil
		}
		return r.settledOwnedWork(ctx, i)
	}
	// Review delivery settles the assignment independently of retained board visibility.
	if task.TaskType.WithDefault() == domain.TaskPRReview {
		if !completing {
			return false, nil
		}
		workflow, found, err := r.Store.GetTaskWorkflow(ctx, task.ID)
		if err != nil {
			return false, err
		}
		if !found || workflow.Operation != nil || !workflow.ReviewDelivered() {
			return false, nil
		}
		if task.TaskAgentLocked || task.TaskAgentStopPending || task.WorkQueueHeld {
			return false, nil
		}
		if ready, err := r.reviewMembersReady(ctx, task); err != nil || !ready {
			return false, err
		}
		if guard, ok := r.Store.(interface {
			ReviewAssignmentReady(context.Context, domain.SessionID) (bool, error)
		}); ok {
			if ready, err := guard.ReviewAssignmentReady(ctx, task.ID); err != nil || !ready {
				return false, err
			}
		}
		return r.settledOwnedWork(ctx, i)
	}
	facts.PRs = slices.Clone(task.PRs)
	facts.Kanban = task.KanbanColumn
	facts.StatusMerged = task.Status == domain.StatusMerged
	policy := workflow.DeliveryPolicy{
		Owner:           workflow.Queue,
		ItemID:          i.ID,
		Revision:        i.Revision,
		AutoMerge:       i.Settings.AutoMerge,
		RequireFeedback: r.FeedbackReady != nil,
		RequireReview:   task.AutoReviewEnabled || i.Settings.AutoReview,
		Reviewer:        i.Settings.PrimaryReviewer(task.SessionRecord),
	}
	if i.ID == "" {
		policy.Owner = workflow.Direct
	}
	err = r.collectDelivery(ctx, i, completing, &facts, &policy)
	if err != nil {
		return false, err
	}
	result := workflow.EvaluateDelivery(facts, policy)
	shadow.Delivery(facts, policy, result, completing)
	r.delivery = &result
	if completing {
		return result.Assignment.OK(), nil
	}
	return result.Readiness.OK(), nil
}

// Preserve short-circuit reads. Later guards may be unavailable or expensive
// and must not turn an ordinary wait into an error.
func (r *leadChecks) collectDelivery(ctx context.Context, i domain.WorkQueueItem, completing bool, f *workflow.DeliveryFacts, p *workflow.DeliveryPolicy) error {
	if !f.Admission(*p, completing).OK() {
		return nil
	}
	if p.AutoMerge && p.RequireFeedback {
		f.Feedback = make([]workflow.Check, len(f.PRs))
		for n, pr := range f.PRs {
			if pr.Merged {
				continue
			}
			check, err := r.feedbackCheck(ctx, f.Lead, pr)
			f.Feedback[n] = check
			if err != nil || !check.OK() {
				return err
			}
		}
	}
	var err error
	f.Work, err = r.ownedWork(ctx, i)
	if err != nil || !f.Work.Settlement().OK() || !f.NeedsReviews(*p) {
		return err
	}
	runs, err := r.currentReviews(ctx)
	if err != nil {
		return err
	}
	f.ReviewsKnown = true
	f.Reviews = slices.Clone(runs)
	if !f.ReviewBarrier(*p).OK() || !p.RequireReview || (p.AutoMerge && workflow.AllMerged(f.PRs)) {
		return nil
	}
	if p.Owner == workflow.Direct {
		// Resolve the inherited or task-local primary exactly as review
		// execution does.
		if r.Reviews == nil {
			return errors.New("task reviewer settings are unavailable")
		}
		settings, err := r.Reviews.TaskReviewerSettings(ctx, f.Lead)
		if err != nil {
			return err
		}
		if len(settings.Reviewers) == 0 || settings.Reviewers[0].Harness == "" || settings.Reviewers[0].Disabled {
			return errors.New("task primary reviewer is unavailable")
		}
		p.Reviewer = settings.Reviewers[0].Harness
	}
	return nil
}

func (r *leadChecks) feedbackCheck(ctx context.Context, id domain.SessionID, pr domain.PRFacts) (workflow.Check, error) {
	url := pr.URL
	ready, err := r.FeedbackReady(ctx, id, url)
	if errors.Is(err, domain.ErrReviewFeedbackPanelPending) {
		return workflow.Check{PRURL: url, HeadSHA: pr.HeadSHA, State: workflow.Blocked, Reason: "panel_pending"}, nil
	}
	if errors.Is(err, domain.ErrReviewFeedbackSnapshotPending) {
		return workflow.Check{PRURL: url, HeadSHA: pr.HeadSHA, State: workflow.Unknown, Reason: "snapshot_pending"}, nil
	}
	if err != nil || !ready {
		return workflow.Check{PRURL: url, HeadSHA: pr.HeadSHA, State: workflow.Unknown, Reason: "feedback_pending"}, err
	}
	var check workflow.Check
	err = r.Store.WithPRFeedbackSnapshot(ctx, func(ctx context.Context) error {
		var readErr error
		check, readErr = r.storedFeedbackCheck(ctx, pr)
		return readErr
	})
	return check, err
}

func (r *leadChecks) storedFeedbackCheck(ctx context.Context, pr domain.PRFacts) (workflow.Check, error) {
	url := pr.URL
	tracked, found, err := r.Store.GetPR(ctx, url)
	if err != nil || !found {
		return workflow.Check{PRURL: url, HeadSHA: pr.HeadSHA, State: workflow.Unknown, Reason: "pr_unavailable"}, err
	}
	// The PR may have advanced since the session read. Never apply the
	// new head's feedback to the earlier snapshot or read further guards.
	if tracked.HeadSHA != pr.HeadSHA {
		return workflow.Check{PRURL: url, HeadSHA: tracked.HeadSHA, State: workflow.Unknown, Reason: "feedback_head_changed"}, nil
	}
	if tracked.ReviewPartial {
		return workflow.Check{PRURL: url, HeadSHA: tracked.HeadSHA, State: workflow.Unknown, Reason: "snapshot_pending"}, nil
	}
	comments, err := r.Store.ListPRComments(ctx, url)
	if err != nil {
		return workflow.Check{}, err
	}
	reviews, err := r.Store.ListPRReviews(ctx, url)
	if err != nil {
		return workflow.Check{}, err
	}
	items, excluded := domain.StoredReviewFeedback(tracked.Author, tracked.Review, comments, reviews)
	check := workflow.Feedback(items, excluded)
	check.PRURL, check.HeadSHA = url, tracked.HeadSHA
	return check, nil
}

// reviewMembersReady verifies live runtimes before an open review task releases
// its lane. Persisted idle activity alone is not evidence of recovery readiness.
func (r SessionRuntime) reviewMembersReady(ctx context.Context, task domain.Session) (bool, error) {
	if !task.IsTerminated && !task.TaskAgentArchived && task.StatusReadiness != "ready" {
		return false, nil
	}
	rows, err := r.Store.ListSessions(ctx, task.ProjectID)
	if err != nil {
		return false, err
	}
	for _, rec := range rows {
		if rec.TaskParentID != task.ID || rec.IsTerminated || rec.TaskAgentArchived {
			continue
		}
		member, err := r.Sessions.Get(ctx, rec.ID)
		if err != nil {
			return false, err
		}
		if member.ID != rec.ID || member.TaskParentID != task.ID || member.StatusReadiness != "ready" {
			return false, nil
		}
	}
	return true, nil
}

// settledOwnedWork is shared by milestone completion and incomplete-turn detection.
func (r SessionRuntime) settledOwnedWork(ctx context.Context, i domain.WorkQueueItem) (bool, error) {
	work, err := r.ownedWork(ctx, i)
	return err == nil && work.Settlement().OK(), err
}

func (r SessionRuntime) ownedWork(ctx context.Context, i domain.WorkQueueItem) (workflow.OwnedWork, error) {
	var work workflow.OwnedWork
	var requests []domain.CoordinationWork
	var err error
	if i.ID == "" {
		st, ok := r.Store.(interface {
			ListTaskAutoMergeWork(context.Context, domain.SessionID) ([]domain.CoordinationWork, error)
		})
		if !ok {
			return work, errors.New("task work guard unavailable")
		}
		requests, err = st.ListTaskAutoMergeWork(ctx, i.LeadSessionID)
	} else {
		requests, err = r.Store.ListWorkQueueOwnedRequests(ctx, i.ID)
	}
	if err != nil {
		return work, err
	}
	check := workflow.RequestSettlement(i.ID, i.LeadSessionID, i.OrchestratorID, requests)
	work.Requests = check
	switch check.Reason {
	case "request_limit":
		return work, fmt.Errorf("too many requests to verify completion safely")
	case "delivery_unknown":
		return work, fmt.Errorf("request %s has uncertain delivery; inspect its receipt before continuing", check.Evidence)
	}
	if !check.OK() {
		return work, nil
	}
	rows, err := r.Store.ListSessions(ctx, i.ProjectID)
	if err != nil {
		return work, err
	}
	for _, rec := range rows {
		if rec.ID != i.LeadSessionID && rec.TaskParentID != i.LeadSessionID {
			continue
		}
		if rec.TaskAgentLocked || rec.TaskAgentArchived || rec.IsTerminated {
			continue
		}
		work.Members = append(work.Members, workflow.Member{ID: rec.ID, Activity: rec.Activity.State, Checkpoint: rec.Metadata.ConversationCheckpointUnsettled})
		member := &work.Members[len(work.Members)-1]
		if !member.Settlement().OK() {
			return work, nil
		}
		if domain.NormalizeSessionMode(rec.Mode) == domain.SessionModeChat {
			conv, err := r.Store.ConversationForSession(ctx, rec.ID)
			if errors.Is(err, domain.ErrNoConversation) {
				continue
			}
			if err != nil {
				return work, err
			}
			settled, err := r.Store.LatestVisibleUserTurnSettled(ctx, conv.ID, rec.ID)
			if err == nil && !settled && rec.ID == i.LeadSessionID && documentSpawnCompleted(i, requests) {
				// A presented document can complete its spawn without ever
				// sending a lead prompt. Hidden or queued turns still count.
				var started bool
				started, err = r.Store.HasConversationTurns(ctx, conv.ID)
				settled = err == nil && !started
			}
			member.TurnPending = !settled
			if err != nil || !settled {
				return work, err
			}
		}
	}
	return work, nil
}

// The no-turn exception belongs only to the exact Planning spawn whose
// presentation settled without dispatching a prompt. RequestSettlement
// has already verified all owned work, including outstanding callbacks.
func documentSpawnCompleted(i domain.WorkQueueItem, requests []domain.CoordinationWork) bool {
	if i.ID == "" || i.Settings.TaskType != domain.TaskPlanning || i.Settings.WorkflowRef == "" {
		return false
	}
	return slices.ContainsFunc(requests, func(w domain.CoordinationWork) bool {
		return w.ID == domain.WorkQueueLeadRequestID(i.ID) && w.Operation == "spawn" &&
			w.TargetSessionID == i.LeadSessionID && w.CallerSessionID == i.OrchestratorID &&
			w.Phase == "finished" && w.Outcome == "completed" && w.AcceptedAt == nil && w.DispatchStartedAt == nil
	})
}

// Merge applies the item's explicit permission through the ordinary guarded PR
// service. Completion remains a separate read of provider-confirmed facts.
func (r SessionRuntime) Merge(ctx context.Context, i domain.WorkQueueItem, generation int64) error {
	if i.Settings.WorkflowRef != "" {
		return domain.ErrWorkQueueConflict
	}
	if !i.Settings.AutoMerge || !i.Settings.TaskType.Eligibility().AutoMerge {
		return nil
	}
	ready, err := r.MergeReady(ctx, i)
	if err != nil || !ready {
		return err
	}
	task, err := r.Sessions.Get(ctx, i.LeadSessionID)
	if err != nil {
		return err
	}
	if workflow.AllMerged(task.PRs) {
		return nil
	}
	if r.Merger == nil {
		return errors.New("auto merge is unavailable on this host")
	}
	for _, pr := range task.PRs {
		if !workflow.MergeEligibility(pr, i.Settings.AutoMerge).OK() {
			continue
		}
		// Capture this reviewed head; never retry an advanced head with old approval.
		guard := func(ctx context.Context) error {
			return r.queueGuard(ctx, i, generation, pr)
		}
		if err := guard(ctx); err != nil {
			if errors.Is(err, prsvc.ErrPRHeadChanged) || errors.Is(err, prsvc.ErrPRPreconditions) {
				return nil
			}
			return err
		}
		_, err := r.Merger.Merge(ctx, prsvc.MergeRequest{PRID: strconv.Itoa(pr.Number), PRURL: pr.URL, ExpectedHeadSHA: pr.HeadSHA, AllowNoChecks: true, BeforeMerge: guard})
		if err != nil {
			if errors.Is(err, prsvc.ErrPRHeadChanged) || errors.Is(err, prsvc.ErrPRPreconditions) || errors.Is(err, prsvc.ErrPRNotMergeable) || errors.Is(err, prsvc.ErrPRStacked) {
				continue
			}
			return fmt.Errorf("auto merge for PR #%d: %w", pr.Number, err)
		}
	}
	return nil
}

// Cancel consumes cancelled requests after confirmed shutdown.
func (r SessionRuntime) Cancel(ctx context.Context, id string) error {
	return r.Store.CancelWorkQueueRequests(ctx, id, time.Now().UTC())
}

// Starting retains ownership while any owned spawn/input delivery is in flight.
func (r SessionRuntime) Starting(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	if r.Coordination.QueueRequestInFlight(domain.WorkQueueLeadRequestID(item.ID), item.ProjectID) {
		return true, nil
	}
	requests, err := r.Store.ListWorkQueueOwnedRequests(ctx, item.ID)
	if err != nil {
		return false, err
	}
	for _, w := range requests {
		if r.Coordination.QueueRequestInFlight(w.ID, item.ProjectID) {
			return true, nil
		}
	}
	return false, nil
}

func queueMessageMetadata(item domain.WorkQueueItem, intent domain.MessageIntent, requestID string) *domain.MessageMetadata {
	m := domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(requestID), domain.MessagePurpose{Intent: intent}, domain.DaemonMessageIdentity())
	m.RequestID, m.WorkItemID = requestID, item.ID
	m.Workflow = &domain.MessageWorkflowContext{Title: item.Title, State: "followup"}
	if intent == domain.MessageIntentTaskStartRequest {
		m.Workflow.State = "start_requested"
	}
	if item.LeadSessionID != "" {
		m.Subject = &domain.MessageIdentity{Kind: "session", SessionID: item.LeadSessionID, ProjectID: item.ProjectID}
	}
	return m
}

func queueFollowupMetadata(item domain.WorkQueueItem, requestID, reason string) *domain.MessageMetadata {
	m := queueMessageMetadata(item, domain.MessageIntentWorkflowFollowup, requestID)
	m.Workflow.Reason = reason
	return m
}

// ValidateReviewTarget checks a queue draft target before it is saved.
func (r SessionRuntime) ValidateReviewTarget(ctx context.Context, project domain.ProjectID, settings domain.ReviewLaunch) error {
	validator, ok := r.Sessions.(interface {
		ValidateReviewTarget(context.Context, domain.ProjectID, domain.ReviewLaunch) error
	})
	if !ok {
		return fmt.Errorf("PR target validation is unavailable on this host")
	}
	return validator.ValidateReviewTarget(ctx, project, settings)
}

// The original coordination receipt remains interrupted. Only a later human
// input accepted by the same Chat lead can supersede that interruption.
func humanContinuedRoot(ctx context.Context, store humanContinuationStore, i domain.WorkQueueItem, root domain.CoordinationWork, pause domain.WorkQueuePause) (bool, error) {
	if root.Outcome != "interrupted" || root.TargetTurnID == "" || root.TargetSessionID != i.LeadSessionID ||
		root.TargetMode != domain.SessionModeChat || root.WakeState == "delivery_unknown" {
		return false, nil
	}
	var stoppedWhileActiveAt time.Time
	if pause.Stopped && !pause.Cancelled && slices.Contains(pause.Active, i.LeadSessionID) {
		stoppedWhileActiveAt = pause.CapturedAt
	}
	return store.HasWorkQueueHumanContinuation(ctx, i.LeadSessionID, root.TargetTurnID, stoppedWhileActiveAt)
}

// Only an interrupted initial request can be settled by an intentional hold.
// A failure that preceded the hold still requires its ordinary recovery.
func intentionallyHeldRoot(i domain.WorkQueueItem, root domain.CoordinationWork) bool {
	return i.RootHoldOperationID != "" && root.Outcome == "interrupted"
}

// Without a shutdown snapshot, current generations and unfinished inputs can
// prove post-hold work. A historical hold is not evidence about a later crash.
func (r SessionRuntime) inferResumeSnapshot(ctx context.Context, i domain.WorkQueueItem, rows []domain.SessionRecord, requests []domain.CoordinationWork) (domain.WorkQueuePause, error) {
	snapshot := domain.WorkQueuePause{}
	held := map[domain.SessionID]domain.TaskStoppedMember{}
	if i.LastTaskHoldAt == nil {
		snapshot.Agents = []domain.SessionID{i.LeadSessionID}
	} else {
		snapshot.CapturedAt = *i.LastTaskHoldAt
		members, err := r.Store.ListLatestTaskHoldMembers(ctx, i.LeadSessionID)
		if err != nil {
			return snapshot, err
		}
		for _, member := range members {
			held[member.SessionID] = member
		}
	}
	for _, w := range requests {
		if w.Phase != "finished" && w.TargetSessionID != "" &&
			(i.LastTaskHoldAt == nil || w.CreatedAt.After(*i.LastTaskHoldAt)) {
			snapshot.Agents = append(snapshot.Agents, w.TargetSessionID)
		}
	}
	for _, rec := range rows {
		if rec.ID != i.LeadSessionID && rec.TaskParentID != i.LeadSessionID {
			continue
		}
		member, wasHeld := held[rec.ID]
		if wasHeld && member.RuntimeLaunchID == rec.Metadata.RuntimeLaunchID && member.ControllerGeneration == rec.Metadata.ControllerGeneration {
			continue // This exact generation has a confirmed hold stop receipt.
		}
		if i.LastTaskHoldAt != nil && (rec.ID == i.LeadSessionID || wasHeld) {
			snapshot.Agents = append(snapshot.Agents, rec.ID)
		}
		if rec.Activity.State == domain.ActivityActive || rec.Activity.State == domain.ActivityBlocked || rec.Metadata.ConversationCheckpointUnsettled {
			snapshot.Agents = append(snapshot.Agents, rec.ID)
			snapshot.Active = append(snapshot.Active, rec.ID)
		}
	}
	return snapshot, nil
}

func (r SessionRuntime) queueGuard(ctx context.Context, i domain.WorkQueueItem, generation int64, pr domain.PRFacts) error {
	project, found, err := r.Store.GetProject(ctx, string(i.ProjectID))
	if err != nil {
		return err
	}
	if !found || !project.ArchivedAt.IsZero() {
		return domain.ErrWorkQueueConflict
	}
	tracked, found, err := r.Store.GetPR(ctx, pr.URL)
	if err != nil {
		return err
	}
	if !found || tracked.SessionID != i.LeadSessionID || tracked.HeadSHA != pr.HeadSHA {
		return prsvc.ErrPRHeadChanged
	}
	delivery, err := r.Delivery(ctx, i)
	if err != nil {
		return err
	}
	if !delivery.Readiness.OK() {
		return prsvc.ErrPRPreconditions
	}
	// Reviewer edits do not revise the queue item. Re-read the preference
	// after collecting feedback, owned work and current-head reviews.
	if err := r.checkQueueReviewer(ctx, i, delivery.Policy.RequireReview, delivery.Policy.Reviewer); err != nil {
		return err
	}
	// Read Stop/cancel intent last, after potentially slow readiness work.
	q, found, err := r.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil {
		return err
	}
	if !found || !workflow.QueueGeneration(generation, q).OK() {
		return domain.ErrWorkQueueConflict
	}
	current, found, err := r.Store.GetWorkQueueItem(ctx, i.ID)
	if err != nil {
		return err
	}
	if !found || !workflow.QueueItem(i, current).OK() {
		return domain.ErrWorkQueueConflict
	}
	if held, err := budgetBlocked(ctx, r.Store, i.ID); err != nil {
		return err
	} else if held {
		return prsvc.ErrPRPreconditions
	}
	return ctx.Err()
}

func (r SessionRuntime) checkQueueReviewer(ctx context.Context, item domain.WorkQueueItem, required bool, reviewer domain.ReviewerHarness) error {
	lead, found, err := r.Store.GetSession(ctx, item.LeadSessionID)
	if err != nil {
		return err
	}
	if !found || lead.ID != item.LeadSessionID || (item.Settings.AutoReview || lead.AutoReviewEnabled) != required {
		return prsvc.ErrPRPreconditions
	}
	if required && item.Settings.PrimaryReviewer(lead) != reviewer {
		return prsvc.ErrPRPreconditions
	}
	return nil
}

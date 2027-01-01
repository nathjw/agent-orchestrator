package domain

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// ErrWorkQueueConflict fences stale edits and workflow transitions.
var ErrWorkQueueConflict = errors.New("work queue changed; refresh and try again")

// ErrWorkQueueProjectArchived rejects edits after a concurrent project archive.
var ErrWorkQueueProjectArchived = errors.New("project archived before queue update")

// ErrWorkQueueWorkflow identifies invalid queue workflow selections.
var ErrWorkQueueWorkflow = errors.New("choose a compatible published workflow in this project")

// ErrWorkQueueItemRetired prevents reusing a deleted work item identity.
var ErrWorkQueueItemRetired = errors.New("work item identity is retired; use a new request ID")

// WorkQueueSettings snapshots the execution choices for one queued assignment.
// It contains no project environment, credentials or mutable project reference.
type WorkQueueSettings struct {
	WorkflowPanelKey  string             `json:"workflowPanelKey,omitempty" description:"Revalidate this panel preview against the host before binding the review team."`
	WorkflowPublisher *WorkflowPublisher `json:"workflowPublisher,omitempty"`

	WorkflowSnapshot    string           `json:"workflowSnapshot,omitempty"`
	WorkflowRef         string           `json:"workflowRef,omitempty"`
	UseMemories         bool             `json:"useMemories,omitempty"`
	Review              *ReviewLaunch    `json:"review,omitempty"`
	RequestedOutput     RequestedOutput  `json:"requestedOutput,omitempty" enum:"artifact,plan,exploration,work_proposals"`
	TaskType            TaskType         `json:"taskType,omitempty" enum:"implementation,planning,pr_review"`
	MaxCostUSD          *int64           `json:"maxCostUsd,omitempty" minimum:"0" maximum:"1000000000"`
	Lead                RoleOverride     `json:"lead"`
	TaskAgents          []AgentPreset    `json:"taskAgents"`
	Reviewer            ReviewerConfig   `json:"reviewer"`
	AdditionalReviewers []ReviewerConfig `json:"additionalReviewers,omitempty"`
	AutoReview          bool             `json:"autoReview"`
	AutoMerge           bool             `json:"autoMerge,omitempty"`
	Mode                SessionMode      `json:"mode" enum:"chat,tui"`
}

// UnboundImplementation identifies saved work missing the approved execution
// binding. Such items may reconcile receipts but must not create new inputs.
func (s WorkQueueSettings) UnboundImplementation() bool {
	return s.TaskType.WithDefault() == TaskImplementation && (s.WorkflowRef == "" || s.WorkflowSnapshot == "")
}

// PrimaryReviewer uses the same persisted preference as Auto Review. Queue
// launch seeds the owned lead with the admission choice, and saving the task
// roster updates that preference in the same transaction. An unbound session
// or an inherited project default cannot replace the queue's choice.
func (s WorkQueueSettings) PrimaryReviewer(lead SessionRecord) ReviewerHarness {
	if s.AutoReview && (!lead.WorkQueueOwned || lead.ReviewerHarness == "") {
		return s.Reviewer.Harness
	}
	return lead.PreferredReviewerHarness()
}

// PreferredReviewerHarness includes queue inheritance without materializing
// the default as an explicit session choice.
func (s SessionRecord) PreferredReviewerHarness() ReviewerHarness {
	if s.ReviewerHarness != "" {
		return s.ReviewerHarness
	}
	return s.WorkQueueInheritedReviewer.Harness
}

// WorkQueueWorkflowInstructions carries the user's saved queue workflow across
// initial launch, controller restore and corrective messages. A task's freeform
// prompt does not remove this explicitly configured project workflow.
// Corrective messages reserve 2048 bytes of the 4096-byte transport limit for
// operator text. Omit redundant item/project IDs: request metadata carries identity,
// and project IDs have no length cap. Keep the rendered instructions within budget.
func WorkQueueWorkflowInstructions(item WorkQueueItem) string {
	switch item.Settings.TaskType.WithDefault() {
	case TaskPlanning:
		return "## Project work queue workflow\n\nThis is a Planning task. " + PlanningWorkflowInstructions + "\n\nKeep progress, blockers and completion in the task conversation. Send Orchestrator reports only when explicitly requested. The lane can settle after explicit acceptance and pending agents/messages settle, without a PR or execution of proposals. Existing stop, pause, cost and queue ownership guards apply."
	case TaskPRReview:
		return "## Project work queue workflow\n\nThis is a PR Review task. Perform the requested review. Implementation Auto Merge and automatic CI, conflict and review-comment fixing do not apply. Review completion leaves the task open for passive PR tracking; new commits do not start another review. Existing task stop, pause, cost and queue ownership rules still apply."
	}
	finish := "Reach a PR ready to merge after any configured automatic review; leave merging to the user."
	if item.Settings.AutoMerge {
		finish = "Auto merge is enabled: the daemon merges after its review/check guards pass. The task stays open until the tracked PR is merged. Do not merge it yourself. Follow-up requests to this same lead after a successful merge retain this saved workflow. For each follow-up, start a fresh branch from the current project default branch unless instructed otherwise, then open and claim a new PR in this session namespace; the daemon resumes automation when that open PR is tracked and the lane is available. Stop and cancellation remain authoritative."
	}
	return fmt.Sprintf("## Project work queue workflow\n\nThis user-configured queue workflow authorizes: implement, verify, commit the task branch, push it and open/update its PR. Track the PR with ao session claim-pr PR --no-takeover; branch discovery alone is insufficient. When the PR is ready, follow the task's review policy, then end the turn so automatic review can start when enabled. Do not watch or poll for CI, reviews or merge. Address CI failures and review comments as they arrive. The daemon delivers them when enabled. %s\n\nKeep progress, blockers and completion here. Send Orchestrator reports only when explicitly requested; do not send unsolicited updates. Register requested artifacts and return their links here.\n\nNever diagnose or delegate diagnosis of Orchestrator, daemon, reviewer, harness or transport failures. The daemon owns bounded automatic retries; persistent application failures require manual intervention. Do not manually retrigger failed reviews, change permissions or models, or spend turns investigating application failures. An ended turn, local commit or artifact is not a finished item. The saved queue workflow supplies publishing authority; do not ask again just because the brief is freeform. Direct human read-only, local-only, review-only, do-not-publish or Stop restrictions still win: report conflicts. Keep work in the existing lead; never replace it to bypass a blocker. Use normal harness approvals, requesting an outside-sandbox Git/AO command when needed.", finish)
}

// Validate bounds settings before any queue item can reserve a lane.
func (s WorkQueueSettings) Validate() error {
	if err := s.TaskType.ValidateWorkflow(s.WorkflowRef); err != nil {
		return err
	}
	if err := s.Review.Validate(s.TaskType); err != nil {
		return err
	}
	if !s.RequestedOutput.Valid() {
		return fmt.Errorf("invalid output preference")
	}
	if err := s.TaskType.ValidateCreation(); err != nil {
		return err
	}
	if err := s.TaskType.ValidateAutomation(s.AutoReview, s.AutoMerge, false, false); err != nil {
		return err
	}
	if err := ValidateMaxCost(s.MaxCostUSD); err != nil {
		return err
	}
	if !s.Lead.Harness.IsKnown() {
		return fmt.Errorf("choose a lead harness")
	}
	if s.Lead.AgentConfig.Model == "" && s.Lead.AgentConfig.Mode == "" {
		return fmt.Errorf("choose a lead model")
	}
	if err := s.Lead.AgentConfig.Validate(); err != nil {
		return fmt.Errorf("lead: %w", err)
	}
	if s.Lead.AgentConfig.Permissions == "" {
		return fmt.Errorf("choose a lead approval setting")
	}
	if _, err := ParseSessionMode(string(s.Mode)); err != nil {
		return err
	}
	if err := ValidateAgentPresets(s.TaskAgents); err != nil {
		return err
	}
	if s.AutoReview && !s.Reviewer.Harness.IsKnown() {
		return fmt.Errorf("choose a reviewer harness")
	}
	if err := s.Reviewer.AgentConfig.Validate(); err != nil {
		return fmt.Errorf("reviewer: %w", err)
	}
	return ValidateAdditionalReviewers(s.AdditionalReviewers)
}

// ProjectWorkQueue contains durable queue intent, independently of agent status.
type ProjectWorkQueue struct {
	ProjectID      ProjectID `json:"projectId"`
	Running        bool      `json:"running"`
	Generation     int64     `json:"generation"`
	Revision       int64     `json:"revision"`
	CompletionRule string    `json:"completionRule" enum:"ready,merged,turn"`
	Error          string    `json:"error,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// WorkQueueLane is one independently scheduled stream in a project queue.
// Items run sequentially unless they opt into parallel work or the lane allows
// an item to overlap another item.
type WorkQueueLane struct {
	ID             string    `json:"id"`
	ProjectID      ProjectID `json:"projectId"`
	Name           string    `json:"name"`
	Paused         bool      `json:"paused"`
	MaxConcurrency int       `json:"maxConcurrency"`
	Position       int64     `json:"position"`
	CreatedAt      time.Time `json:"createdAt"`
}

// WorkQueueLaneSettings excludes identity, order and creation time.
type WorkQueueLaneSettings struct {
	Name           string
	MaxConcurrency int
	Paused         bool
}

func (s WorkQueueLaneSettings) Validate() error {
	if err := ValidateWorkQueueLaneName(s.Name); err != nil {
		return err
	}
	return ValidateWorkQueueLaneConcurrency(s.MaxConcurrency)
}

// WorkQueueAttachment describes daemon-owned bytes retained before a lead exists.
type WorkQueueAttachment struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	MimeType string `json:"mimeType"`
	Bytes    int64  `json:"bytes"`
}

// WorkQueueAttachmentPath binds both bytes and the approved file metadata.
func WorkQueueAttachmentPath(content []byte, name, mime, ext string) string {
	return workQueueAttachmentPath(sha256.Sum256(content), name, mime, ext)
}

func workQueueAttachmentPath(hash [sha256.Size]byte, name, mime, ext string) string {
	identity := sha256.Sum256([]byte(fmt.Sprintf("%x:%s:%s", hash, name, strings.ToLower(strings.TrimSpace(mime)))))
	return fmt.Sprintf("attachment-%x%s", identity, ext)
}

// VerifiedFingerprint returns the raw byte digest only for the saved identity.
func (a WorkQueueAttachment) VerifiedFingerprint(content []byte) (string, bool) {
	if int64(len(content)) != a.Bytes {
		return "", false
	}
	return a.VerifiedDigest(sha256.Sum256(content))
}

// VerifiedDigest checks a digest computed over exactly a.Bytes canonical bytes.
func (a WorkQueueAttachment) VerifiedDigest(hash [sha256.Size]byte) (string, bool) {
	_, ext, ok := strings.Cut(a.Path, ".")
	if !ok || a.Bytes <= 0 {
		return "", false
	}
	name := a.Name
	if name == a.Path {
		name = "" // saveAttachments supplies the canonical name for unnamed uploads.
	}
	if workQueueAttachmentPath(hash, name, a.MimeType, "."+ext) != a.Path {
		return "", false
	}
	return fmt.Sprintf("%x", hash), true
}

// WorkQueueAgent preserves the submitting agent's identity even after it is removed.
type WorkQueueAgent struct {
	RunID     AutomationRunID `json:"runId,omitempty"`
	SessionID SessionID       `json:"sessionId"`
	Name      string          `json:"name"`
}

// ErrWorkQueueDependency rejects invalid dependency graphs.
var ErrWorkQueueDependency = errors.New("invalid work item dependencies")

// ErrWorkQueueItemRequired prevents deleting an item referenced by other work.
var ErrWorkQueueItemRequired = errors.New("work item is required by other work items")

// WorkQueueDependency identifies related work even outside the bounded queue page.
type WorkQueueDependency struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	LaneID  string `json:"laneId"`
	State   string `json:"state"`
	Outcome string `json:"outcome,omitempty"`
	Draft   bool   `json:"draft,omitempty"`
}

// WorkQueueItem is an assignment's durable history, not a stored session status.
type WorkQueueItem struct {
	DraftReceipt      *AutomationDraftReceipt `json:"-"` // Scheduled worker receipt, independent of the mutable item.
	WorkflowReaderKey string                  `json:"-"` // Write precondition only, never part of the saved settings.

	ObsoleteAgents   bool                  `json:"-"`
	TaskGroupID      string                `json:"taskGroupId,omitempty"`
	TaskGroupChange  *TaskGroupRef         `json:"-"`
	DependencyIDs    []string              `json:"dependencyIds,omitempty"`
	Dependencies     []WorkQueueDependency `json:"dependencies,omitempty"`
	Dependents       []WorkQueueDependency `json:"dependents,omitempty"`
	RaisedByAgent    *WorkQueueAgent       `json:"raisedByAgent,omitempty"`
	ID               string                `json:"id"`
	CreationHash     string                `json:"-"`
	ProjectID        ProjectID             `json:"projectId"`
	LaneID           string                `json:"laneId"`
	Position         int64                 `json:"position"`
	Title            string                `json:"title,omitempty" maxLength:"120"`
	Parallelisable   bool                  `json:"parallelisable,omitempty"`
	Category         string                `json:"category,omitempty" enum:"feature,bug,chore,other"`
	Draft            bool                  `json:"draft,omitempty"`
	Prompt           string                `json:"prompt"`
	Attachments      []WorkQueueAttachment `json:"attachments,omitempty"`
	Settings         WorkQueueSettings     `json:"settings"`
	State            string                `json:"state" enum:"pending,in_progress,completed"`
	Phase            string                `json:"phase" enum:"pending,starting,running,stopping,paused,blocked,completed"`
	Outcome          string                `json:"outcome,omitempty" enum:"completed,cancelled"`
	Error            string                `json:"error,omitempty"`
	LeadSessionID    SessionID             `json:"leadSessionId,omitempty"`
	OrchestratorID   SessionID             `json:"orchestratorId,omitempty"`
	Attempt          string                `json:"-"`
	DispatchID       string                `json:"-"`
	DispatchAccepted bool                  `json:"-"`
	CancelRequested  bool                  `json:"cancelRequested"`
	RuntimeFailures  int64                 `json:"-"`
	PRCycle          int64                 `json:"-"`
	ResumeGeneration int64                 `json:"-"`
	Revision         int64                 `json:"revision"`
	CreatedAt        time.Time             `json:"createdAt"`
	UpdatedAt        time.Time             `json:"updatedAt"`
	StartedAt        *time.Time            `json:"startedAt,omitempty"`
	CompletedAt      *time.Time            `json:"completedAt,omitempty"`

	// RootHoldOperationID records intentional interruption of an unfinished lead request.
	RootHoldOperationID string `json:"-"`
	// LastTaskHoldAt invalidates queue pause snapshots predating an explicit hold.
	LastTaskHoldAt *time.Time `json:"-"`

	// FollowupFailureRevision identifies one persisted human-intervention fact.
	FollowupFailureRevision int64 `json:"-"`
}

// WorkQueueView is the bounded project screen snapshot.
type WorkQueueView struct {
	Queue    ProjectWorkQueue       `json:"queue"`
	Lanes    []WorkQueueLane        `json:"lanes"`
	Items    []WorkQueueItemSummary `json:"items"`
	Defaults WorkQueueSettings      `json:"defaults"`
	HasMore  bool                   `json:"hasMore"`
}

// WorkQueueItemSummary bounds list responses without repeating every saved brief.
type WorkQueueItemSummary struct {
	WorkflowRef     string                `json:"workflowRef,omitempty"`
	TaskGroupID     string                `json:"taskGroupId,omitempty"`
	Dependencies    []WorkQueueDependency `json:"dependencies,omitempty"`
	Dependents      []WorkQueueDependency `json:"dependents,omitempty"`
	TaskType        TaskType              `json:"taskType" enum:"implementation,planning,pr_review"`
	TaskEligibility TaskEligibility       `json:"taskEligibility"`
	MaxCostUSD      *int64                `json:"maxCostUsd,omitempty" minimum:"0" maximum:"1000000000"`
	RaisedByAgent   *WorkQueueAgent       `json:"raisedByAgent,omitempty"`
	ID              string                `json:"id"`
	ProjectID       ProjectID             `json:"projectId"`
	LaneID          string                `json:"laneId"`
	Position        int64                 `json:"position"`
	Title           string                `json:"title,omitempty" maxLength:"120"`
	Parallelisable  bool                  `json:"parallelisable,omitempty"`
	Category        string                `json:"category,omitempty" enum:"feature,bug,chore,other"`
	Draft           bool                  `json:"draft,omitempty"`
	PromptPreview   string                `json:"promptPreview"`
	Lead            RoleOverride          `json:"lead"`
	TaskAgentCount  int                   `json:"taskAgentCount"`
	AutoReview      bool                  `json:"autoReview"`
	AutoMerge       bool                  `json:"autoMerge,omitempty"`
	Mode            SessionMode           `json:"mode" enum:"chat,tui"`
	State           string                `json:"state" enum:"pending,in_progress,completed"`
	Phase           string                `json:"phase" enum:"pending,starting,running,stopping,paused,blocked,completed"`
	Outcome         string                `json:"outcome,omitempty" enum:"completed,cancelled"`
	Error           string                `json:"error,omitempty"`
	LeadSessionID   SessionID             `json:"leadSessionId,omitempty"`
	CancelRequested bool                  `json:"cancelRequested"`
	Revision        int64                 `json:"revision"`
	CreatedAt       time.Time             `json:"createdAt"`
	UpdatedAt       time.Time             `json:"updatedAt"`
	StartedAt       *time.Time            `json:"startedAt,omitempty"`
	CompletedAt     *time.Time            `json:"completedAt,omitempty"`

	Reviewer            ReviewerConfig   `json:"reviewer"`
	AdditionalReviewers []ReviewerConfig `json:"additionalReviewers,omitempty"`

	// FollowupFailed distinguishes an outstanding delivery or cleanup failure from history.
	FollowupFailed bool `json:"followupFailed,omitempty"`
	// CanCancelFollowup derives the existing human action from current ownership.
	CanCancelFollowup bool `json:"canCancelFollowup,omitempty"`
}

// ValidateWorkQueueCategory restricts labels to the fixed work-item categories.
func ValidateWorkQueueCategory(category string) error {
	switch category {
	case "feature", "bug", "chore", "other":
		return nil
	default:
		return fmt.Errorf("choose Feature, Bug, Chore or Other")
	}
}

// ValidateWorkQueueTitle bounds optional single-line display titles.
func ValidateWorkQueueTitle(title string) error {
	if len([]rune(title)) > 120 || strings.ContainsFunc(title, unicode.IsControl) {
		return fmt.Errorf("use a single-line title of at most 120 characters")
	}
	return nil
}

// A human may save a workflow draft before supplying its question. Keep the
// same size and content limits, including on incomplete drafts.
func (s WorkQueueSettings) ValidatePrompt(prompt string, draft bool) error {
	if draft && (s.WorkflowRef != "" || s.TaskType.WithDefault() == TaskImplementation) && strings.TrimSpace(prompt) == "" && len(prompt) <= 102400 {
		return nil
	}
	return ValidateWorkQueuePrompt(prompt)
}

// ValidateWorkQueuePrompt rejects empty or unbounded briefs without rewriting them.
func ValidateWorkQueuePrompt(prompt string) error {
	if strings.TrimSpace(prompt) == "" || len(prompt) > 102400 || strings.ContainsRune(prompt, '\x00') {
		return fmt.Errorf("enter a prompt of at most 100 KiB")
	}
	return nil
}

// ValidateWorkQueueLaneName keeps names readable in navigation and menus.
func ValidateWorkQueueLaneName(name string) error {
	if name == "" || name != strings.TrimSpace(name) || len([]rune(name)) > 60 || strings.ContainsFunc(name, unicode.IsControl) {
		return fmt.Errorf("use a lane name of 1–60 characters")
	}
	return nil
}

// Work queue lanes default to two concurrent items and may be tuned per lane.
const (
	DefaultWorkQueueLaneConcurrency = 2
	MaxWorkQueueLaneConcurrency     = 100
)

// ValidateWorkQueueLaneConcurrency bounds the lane's concurrent active items.
func ValidateWorkQueueLaneConcurrency(maxConcurrency int) error {
	if maxConcurrency < 1 || maxConcurrency > MaxWorkQueueLaneConcurrency {
		return fmt.Errorf("choose a max concurrency from 1 to %d", MaxWorkQueueLaneConcurrency)
	}
	return nil
}

// WorkQueueRecoveryInput identifies daemon-generated continuation requests.
func WorkQueueRecoveryInput(w CoordinationWork) bool {
	return w.Operation == "send" && (strings.HasPrefix(w.ID, "queue-resume-") || strings.HasPrefix(w.ID, "queue-retry-"))
}

// WorkQueueLeadRequestID gives retries one immutable lead creation identity.
func WorkQueueLeadRequestID(id string) string { return "queue-lead-" + id }

// WorkQueuePause retains which controllers the queue actually stopped.
// Starting must never resurrect tabs the user had already stopped or locked.
type WorkQueuePause struct {
	Cancelled  bool        `json:"cancelled,omitempty"`
	Stopped    bool        `json:"stopped,omitempty"`
	CapturedAt time.Time   `json:"capturedAt"`
	Generation int64       `json:"generation"`
	Agents     []SessionID `json:"agents"`
	Active     []SessionID `json:"active"`
	Reviewer   bool        `json:"reviewer"`
}

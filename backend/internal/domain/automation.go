package domain

import (
	"errors"
	"time"
)

// AutomationID identifies one recurring automation definition.
type AutomationID string

// AutomationRunID identifies one logical occurrence.
type AutomationRunID string

// AutomationRunStatus is the durable lifecycle of an occurrence.
type AutomationRunStatus string

const (
	// AutomationRunPending is waiting to be claimed by the scheduler.
	AutomationRunPending AutomationRunStatus = "pending"
	// AutomationRunSpawning has been claimed and is creating its session.
	AutomationRunSpawning AutomationRunStatus = "spawning"
	// AutomationRunRunning has an active session.
	AutomationRunRunning AutomationRunStatus = "running"
	// AutomationRunCompleted finished successfully.
	AutomationRunCompleted AutomationRunStatus = "completed"
	// AutomationRunFailed could not complete successfully.
	AutomationRunFailed    AutomationRunStatus = "failed"
	AutomationRunCancelled AutomationRunStatus = "cancelled"
	AutomationRunSkipped   AutomationRunStatus = "skipped"
)

// Automation is the durable user-authored recurring definition. RRuleText is
// canonical; Timezone preserves the wall-clock intent used to advance it.
type Automation struct {
	DraftGrant           *AutomationDraftGrant `json:"draftGrant,omitempty"`
	ContinueConversation bool                  `json:"continueConversation,omitempty"`
	CompactAfterSuccess  bool                  `json:"compactAfterSuccess,omitempty"`
	CheckpointName       string                `json:"checkpointName,omitempty"`
	CheckpointGeneration int64                 `json:"checkpointGeneration,omitempty"`
	CheckpointHead       *CheckpointManifest   `json:"checkpointHead,omitempty"`
	FenceCheckpoint      bool                  `json:"-"`

	Trigger      *AutomationTrigger `json:"trigger,omitempty"`
	ArchivedAt   *time.Time         `json:"archivedAt,omitempty"`
	ApprovalMode PermissionMode     `json:"approvalMode,omitempty"`
	UseMemories  bool               `json:"useMemories"`
	MemoryScope  string             `json:"memoryScope,omitempty"`
	Target       string             `json:"target"`
	AccountID    string             `json:"accountId,omitempty"`

	Revision    int64        `json:"revision"`
	ID          AutomationID `json:"id"`
	ProjectID   ProjectID    `json:"projectId"`
	DisplayName string       `json:"displayName"`
	Prompt      string       `json:"prompt"`
	TemplateID  string       `json:"templateId"`
	UseCase     string       `json:"useCase"`
	Kind        SessionKind  `json:"kind"`
	Harness     AgentHarness `json:"harness,omitempty"`
	Model       string       `json:"model,omitempty"`
	Mode        string       `json:"mode,omitempty"`
	Effort      string       `json:"effort,omitempty"`
	RRuleText   string       `json:"rrule"`
	Timezone    string       `json:"timezone"`
	Enabled     bool         `json:"enabled"`
	NextRunAt   time.Time    `json:"nextRunAt"`
	LastRunAt   *time.Time   `json:"lastRunAt,omitempty"`
	CreatedAt   time.Time    `json:"createdAt"`
	UpdatedAt   time.Time    `json:"updatedAt"`
	// LatestRun is populated by list/get service reads for API projection. It is
	// derived from automation_runs and never persisted on the definition row.
	LatestRun *AutomationRun `json:"-"`
}

// AutomationTemplateCustom and AutomationUseCaseUnknown preserve compatibility
// for definitions created before optional origin and purpose metadata existed.
const (
	AutomationTemplateCustom = "custom"
	AutomationUseCaseUnknown = "unknown"
)

// ValidAutomationTemplateID accepts only bundled origins and custom definitions.
func ValidAutomationTemplateID(value string) bool {
	switch value {
	case AutomationTemplateCustom, "daily_pr_review_v1", "daily_issue_triage_v1", "weekly_release_notes_v1":
		return true
	default:
		return false
	}
}

// ValidAutomationUseCase accepts the closed vocabulary of declared purposes.
func ValidAutomationUseCase(value string) bool {
	switch value {
	case "pr_review", "issue_triage", "repo_digest", "ci_triage", "release_notes", "security_audit", "dependency_maintenance", "docs_maintenance", "other", AutomationUseCaseUnknown:
		return true
	default:
		return false
	}
}

// AutomationFilter is the storage/service list contract. Nil filters mean all;
// Limit and Offset are normalized by the service before reaching persistence.
type AutomationFilter struct {
	Archived  bool
	ProjectID *ProjectID
	Enabled   *bool
	Limit     int64
	Offset    int64
}

// AutomationPage is one stable page plus the filtered total.
type AutomationPage struct {
	Items []Automation `json:"items"`
	Total int64        `json:"total"`
}

// AutomationRun is the durable execution record for one occurrence.
type AutomationRun struct {
	MarkPendingOverride *bool `json:"markPendingOverride,omitempty"`

	Event             *AutomationEvent       `json:"event,omitempty"`
	Checkpoint        *CheckpointManifest    `json:"checkpoint,omitempty"`
	ChatTurnID        string                 `json:"-"`
	Sequence          int64                  `json:"-"`
	Source            string                 `json:"source"`
	RequestID         string                 `json:"requestId,omitempty"`
	RetryOf           AutomationRunID        `json:"retryOf,omitempty"`
	RetryContext      *AutomationRetry       `json:"retryContext,omitempty"`
	ReleasedFrom      *int64                 `json:"releasedFrom,omitempty"`
	StopRequested     bool                   `json:"stopRequested,omitempty"`
	WorktreeProjectID ProjectID              `json:"worktreeProjectId,omitempty"`
	Repositories      []AutomationRepository `json:"repositories,omitempty"`
	Standalone        bool                   `json:"-"`
	Held              bool                   `json:"held,omitempty"`
	Stage             string                 `json:"stage,omitempty"`
	TurnResult        string                 `json:"-"`

	Revision       *int64              `json:"revision,omitempty"` // Unknown for pre-upgrade occurrences.
	ID             AutomationRunID     `json:"id"`
	AutomationID   AutomationID        `json:"automationId"`
	ScheduledFor   time.Time           `json:"scheduledFor"`
	SessionID      *SessionID          `json:"sessionId,omitempty"`
	Status         AutomationRunStatus `json:"status"`
	AttemptCount   int64               `json:"attemptCount"`
	ClaimedAt      *time.Time          `json:"claimedAt,omitempty"`
	LeaseExpiresAt *time.Time          `json:"leaseExpiresAt,omitempty"`
	StartedAt      *time.Time          `json:"startedAt,omitempty"`
	FinishedAt     *time.Time          `json:"finishedAt,omitempty"`
	ErrorMessage   string              `json:"errorMessage,omitempty"`
	CreatedAt      time.Time           `json:"createdAt"`
	UpdatedAt      time.Time           `json:"updatedAt"`
}

// AutomationRunFilter selects a stable page of one automation's history.
type AutomationRunFilter struct {
	AutomationID AutomationID
	Status       *AutomationRunStatus
	Limit        int64
	Offset       int64
}

// AutomationRunPage is one run-history page plus the filtered total.
type AutomationRunPage struct {
	Items []AutomationRun `json:"items"`
	Total int64           `json:"total"`
}

// AutomationVersion contains only user configuration, independent of scheduler progress.
type AutomationVersion struct {
	DraftGrant           *AutomationDraftGrant `json:"draftGrant,omitempty"`
	ContinueConversation bool                  `json:"continueConversation,omitempty"`
	CompactAfterSuccess  bool                  `json:"compactAfterSuccess,omitempty"`
	CheckpointName       string                `json:"checkpointName,omitempty"`

	Trigger      *AutomationTrigger `json:"trigger,omitempty"`
	ApprovalMode PermissionMode     `json:"approvalMode,omitempty"`
	UseMemories  bool               `json:"useMemories"`
	MemoryScope  string             `json:"memoryScope,omitempty"`
	Target       string             `json:"target"`
	AccountID    string             `json:"accountId,omitempty"`

	AutomationID AutomationID
	Revision     int64
	ProjectID    ProjectID
	DisplayName  string
	Prompt       string
	Kind         SessionKind
	Harness      AgentHarness
	Model        string
	Mode         string
	Effort       string
	TemplateID   string
	UseCase      string
	RRuleText    string
	Timezone     string
	Enabled      bool
	SavedAt      time.Time
}

// AutomationVersionPage is newest first, with an exclusive cursor stable across saves.
type AutomationVersionPage struct {
	Items      []AutomationVersion
	NextBefore int64
}

const (
	AutomationProject    = "project"
	AutomationStandalone = "standalone"
	AutomationWorktree   = "worktree"
)

// AutomationAgent describes host-specific Chat capabilities, independent of login.
type AutomationAgent struct {
	ContinueConversation                 bool
	CompactAfterSuccess                  bool
	CompactionUnavailable                string
	ContinuationUnavailable              string
	Harness                              AgentHarness
	ApprovalModes                        []PermissionMode
	Unavailable                          string
	MemoryStatus, MemoryScope, MemoryKey string
}

// AutomationTurn is the immutable receipt for the single assigned inference.
// A session exit or an unrelated assistant update cannot substitute for it.
type AutomationTurn struct {
	TurnID                string               `json:"turnId,omitempty"`
	EffectiveApprovalMode PermissionMode       `json:"effectiveApprovalMode,omitempty"`
	Brief                 string               `json:"brief,omitempty"`
	ID                    AutomationRunID      `json:"id"`
	SessionID             SessionID            `json:"sessionId"`
	StartedAt             time.Time            `json:"startedAt"`
	FinishedAt            time.Time            `json:"finishedAt"`
	Outcome               string               `json:"outcome"`
	Answer                string               `json:"answer,omitempty"`
	Truncated             bool                 `json:"truncated,omitempty"`
	Error                 string               `json:"error,omitempty"`
	Artifacts             []AutomationArtifact `json:"artifacts,omitempty"`
	// Preserve evidence of the full answer even when the run receipt clips it.
	AnswerSHA256 string `json:"answerSHA256,omitempty"`
}

type AutomationArtifact struct {
	ID   string `json:"id"`
	Path string `json:"path"`
}

type AutomationRequest struct {
	ID, Fingerprint string
}

var ErrAutomationRequestConflict = errors.New("automation request identity has already been used")

// AutomationRepository describes a selected registered repository. Only runs
// carry commit evidence. Never include a remote URL or host checkout path.
type AutomationRepository struct {
	Name         string `json:"name"`
	RelativePath string `json:"relativePath"`
	Remote       string `json:"remote"`
	Branch       string `json:"branch"`
	SHA          string `json:"sha,omitempty"`
}

func RestrictedAutomation(target string) bool {
	return target == AutomationStandalone || target == AutomationWorktree
}

func (r AutomationRun) Restricted() bool {
	return r.Standalone || r.WorktreeProjectID != ""
}

// AutomationRetry preserves the original input reference and evidence of
// possible effects, even if a linked session is later removed.
type AutomationRetry struct {
	OriginalRunID        AutomationRunID     `json:"originalRunId"`
	OriginalRevision     int64               `json:"originalRevision"`
	OriginalScheduledFor time.Time           `json:"originalScheduledFor"`
	ChangedFields        []string            `json:"changedFields"`
	PriorStatus          AutomationRunStatus `json:"priorStatus"`
	PriorSessionID       SessionID           `json:"priorSessionId,omitempty"`
	PriorTurnOutcome     string              `json:"priorTurnOutcome,omitempty"`
	PriorArtifactCount   int                 `json:"priorArtifactCount"`
	PriorEffects         string              `json:"priorEffects"`
}

const (
	AutomationResetCheckpoint   = "reset-checkpoint"
	AutomationRetryFinalization = "retry-finalization"
	AutomationRunNow            = "run-now"
	AutomationRetryRun          = "retry"
	AutomationStop              = "stop"
	AutomationRelease           = "release"
	AutomationSkip              = "skip"
	AutomationArchive           = "archive"
	AutomationRestore           = "restore"
)

type AutomationControl struct {
	MarkPendingOverride *bool  `json:",omitempty"`
	ExpectedGeneration  *int64 `json:",omitempty"`

	Action           string
	AutomationID     AutomationID
	RunID            AutomationRunID
	ExpectedRevision int64
	ExpectedAttempt  *int64
	Reason           string
}

type AutomationControlResult struct {
	Automation *Automation    `json:"automation,omitempty"`
	Run        *AutomationRun `json:"run,omitempty"`
}

var ErrAutomationChanged = errors.New("automation or run changed")

const AutomationInteractionFailure = "Scheduled Chat unexpectedly requested human approval or input. The run was stopped."

var ErrAutomationTurnActive = errors.New("scheduled Chat turn still active")

var ErrAutomationHeld = errors.New("resolve held occurrences before resume")

// Package coordination tracks explicitly requested agent work and delivers a
// daemon-authored turn outcome to its caller without depending on an LLM report.
package coordination

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

var (
	// ErrAssignmentRevoked is definitive loss of ownership or evidence.
	// A pause, hold or inconclusive read is never a revocation.
	ErrAssignmentRevoked = errors.New("workflow assignment revoked")
	// ErrDeliveryDeferred leaves work queued while a recipient cannot take input.
	ErrDeliveryDeferred = errors.New("recipient cannot safely accept input yet")
	// ErrDeliveryUncertain preserves an unproven provider acceptance boundary.
	ErrDeliveryUncertain = errors.New("provider acceptance is uncertain")
)

// MaxSpawnPromptBytes bounds the ordinary task-agent launch prompt.
const MaxSpawnPromptBytes = 100 << 10

// Input is the normalized request saved before any provider I/O.
type Input struct {
	workflowAgent      bool
	WorkflowGeneration int64 `json:"-"`
	// ProducerMetadata is internal-only; public DTOs cannot supply provenance.
	ProducerMetadata   *domain.MessageMetadata `json:"-"`
	Purpose            domain.MessagePurpose   `json:"purpose,omitzero"`
	PauseID            string                  `json:"pauseId,omitempty"`
	PauseStage         string                  `json:"pauseStage,omitempty"`
	RequestID          string                  `json:"requestId" minLength:"1" maxLength:"96"`
	CallerSessionID    domain.SessionID        `json:"callerSessionId"`
	NotificationPolicy string                  `json:"notificationPolicy" enum:"on-completion"`
	Operation          string                  `json:"operation" enum:"spawn,send,steer"`
	TargetSessionID    domain.SessionID        `json:"targetSessionId,omitempty"`
	Message            string                  `json:"message,omitempty" maxLength:"102400"`
	Spawn              *SpawnSpec              `json:"spawn,omitempty"`
	AfterRequests      []string                `json:"afterRequests,omitempty" maxItems:"16"`
}

// SpawnSpec contains only the CLI's declarative start choices. Internal fork
// callbacks, lifecycle hooks and caller-supplied idempotency hashes are excluded.
type SpawnSpec struct {
	WorkflowPublisher *domain.WorkflowPublisher `json:"workflowPublisher,omitempty"`

	WorkflowRef         string                 `json:"workflowRef,omitempty"`
	WorkflowSnapshot    string                 `json:"workflowSnapshot,omitempty"`
	WorkflowItem        string                 `json:"workflowItem,omitempty"`
	QueueGroupID        string                 `json:"queueGroupId,omitempty"`
	UseMemories         *bool                  `json:"useMemories,omitempty"`
	Review              *domain.ReviewLaunch   `json:"review,omitempty"`
	TaskType            domain.TaskType        `json:"taskType,omitempty" enum:"implementation,planning,pr_review"`
	MaxCostUSD          *int64                 `json:"maxCostUsd,omitempty"`
	TaskParentID        domain.SessionID       `json:"taskParentId,omitempty"`
	ProjectID           domain.ProjectID       `json:"projectId,omitempty"`
	IssueID             domain.IssueID         `json:"issueId,omitempty"`
	TrackerProvider     domain.TrackerProvider `json:"trackerProvider,omitempty"`
	Kind                domain.SessionKind     `json:"kind,omitempty"`
	Harness             domain.AgentHarness    `json:"harness,omitempty"`
	Branch              string                 `json:"branch,omitempty"`
	BaseBranch          string                 `json:"baseBranch,omitempty"`
	Mode                domain.SessionMode     `json:"mode,omitempty"`
	ApprovalMode        domain.PermissionMode  `json:"approvalMode,omitempty"`
	Prompt              string                 `json:"prompt,omitempty"`
	Model               string                 `json:"model,omitempty"`
	Effort              string                 `json:"effort,omitempty"`
	EffortOverride      bool                   `json:"effortOverride,omitempty"`
	AccountID           string                 `json:"accountId,omitempty"`
	RequestedOutput     domain.RequestedOutput `json:"requestedOutput,omitempty"`
	DisplayName         string                 `json:"displayName"`
	DisplayNameExplicit bool                   `json:"displayNameExplicit,omitempty"`
	AgentConfigResolved bool                   `json:"agentConfigResolved,omitempty"`
	AgentMode           string                 `json:"agentMode,omitempty"`
	ReviewerOverride    *domain.ReviewerConfig `json:"reviewerOverride,omitempty"`
	AutoReviewOverride  *bool                  `json:"autoReviewOverride,omitempty"`
	DeferInitialPrompt  bool                   `json:"deferInitialPrompt,omitempty"`
}

func (spec SpawnSpec) config(caller domain.SessionID, requestID, requestHash string) ports.SpawnConfig {
	kind := spec.Kind
	if kind == "" {
		kind = domain.KindWorker
	}
	cfg := ports.SpawnConfig{UseMemoriesOverride: spec.UseMemories, Review: spec.Review, TaskType: spec.TaskType, MaxCostUSD: spec.MaxCostUSD, TaskParentID: spec.TaskParentID, ProjectID: spec.ProjectID, IssueID: spec.IssueID,
		CoordinationRequestID: requestID, CoordinationPrompt: spec.Prompt,
		ParentSessionID: caller, TrackerProvider: spec.TrackerProvider, Kind: kind, Harness: spec.Harness,
		Branch: spec.Branch, BaseBranch: spec.BaseBranch, RequireNewBranch: spec.Branch != "" && spec.BaseBranch != "",
		RequestedMode: spec.Mode, AgentConfig: ports.AgentConfig{Model: spec.Model, Effort: spec.Effort, Permissions: spec.ApprovalMode, Mode: spec.AgentMode},
		EffortOverride: spec.EffortOverride, AgentAccountID: spec.AccountID, RequestedOutput: spec.RequestedOutput,
		DisplayName: spec.DisplayName, DisplayNameExplicit: spec.DisplayNameExplicit,
		ClientRequestID: domain.CoordinationWorkDeliveryID(requestID), ClientRequestHash: requestHash,
		AgentConfigResolved: spec.AgentConfigResolved, ReviewerOverride: spec.ReviewerOverride, AutoReviewOverride: spec.AutoReviewOverride}
	if spec.QueueGroupID != "" {
		cfg.TaskGroup = &domain.TaskGroupLaunch{Group: domain.TaskGroupRef{ID: spec.QueueGroupID}, SavedAssignment: true}
	}
	if spec.Review != nil {
		review := *spec.Review
		review.Brief = spec.Prompt
		cfg.Review = &review
	}
	if spec.DeferInitialPrompt {
		if spec.WorkflowRef != "" {
			cfg.WorkflowRef = spec.WorkflowRef
			cfg.WorkflowPublisher = spec.WorkflowPublisher
			cfg.WorkflowLaunch = domain.WorkflowLaunch{RequestID: requestID, Item: spec.WorkflowItem, Snapshot: spec.WorkflowSnapshot, Brief: spec.Prompt}
		}
		cfg.CoordinationRequestID = ""
		cfg.CoordinationPrompt = ""
	}
	return cfg
}

// Store owns durable request identity, outcomes, native evidence and wakeups.
type Store interface {
	ConversationForSession(context.Context, domain.SessionID) (domain.ConversationRecord, error)
	UpsertActivity(context.Context, string, string, domain.ConversationActivity, time.Time) error
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	GetSessionByClientRequestID(context.Context, string) (domain.SessionRecord, bool, error)
	ReserveCoordinationWork(context.Context, domain.CoordinationWork) (domain.CoordinationWork, bool, error)
	GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error)
	ReconcileWorkQueueAttention(context.Context, string, time.Time) error
	ListCoordinationWorkByCaller(context.Context, domain.SessionID, int) ([]domain.CoordinationWork, error)
	ListOutstandingCoordinationWork(context.Context, int) ([]domain.CoordinationWork, error)
	SetCoordinationTarget(context.Context, string, domain.SessionID, domain.SessionMode, time.Time) (bool, error)
	BeginCoordinationDispatch(context.Context, string, domain.SessionMode, string, time.Time) (bool, error)
	AdmitQueueAttentionRecovery(context.Context, string, domain.SessionID) (bool, error)
	DeferCoordinationDispatch(context.Context, string, time.Time) error
	AcceptCoordinationChatTurn(context.Context, string, string, time.Time) error
	FinishCoordinationWork(context.Context, string, string, string, string, time.Time) error
	BeginCoordinationWake(context.Context, string, time.Time) (bool, error)
	SetCoordinationWakeState(context.Context, string, string, string, time.Time) error
	TouchCoordinationWork(context.Context, string, time.Time) error
	CoordinationNativeProtocol(context.Context, domain.SessionID, string) (bool, error)
	CoordinationChatTurn(context.Context, domain.SessionID, string) (domain.ConversationTurn, string, bool, error)
	CoordinationChatTurnByID(context.Context, domain.SessionID, string) (domain.ConversationTurn, string, bool, error)
	CoordinationJoinForMember(context.Context, string) (string, domain.SessionID, bool, error)
	SetCoordinationJoinMessage(context.Context, string, string) (string, error)
}

// Spawner reuses ordinary session creation with a stable request identity.
type Spawner interface {
	Spawn(context.Context, ports.SpawnConfig) (domain.Session, int, int, error)
}

// Messenger preserves the native protocol's semantic acceptance and idempotency
// contracts. Steer returns the actual AO turn that absorbed the guidance.
type Messenger interface {
	Submit(context.Context, domain.SessionID, string, string, domain.SessionID, *domain.MessageMetadata) error
	Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error)
}

// InputGate fences new delegation against locking or replacing its caller.
type InputGate interface {
	AcquireSessionInput(domain.SessionID) (func(), bool)
}

// Deps supplies existing session/controller boundaries and the recovery clock.
type Deps struct {
	AdmitWorkflowAgent  func(context.Context, domain.CoordinationWork) error
	DrainWorkflowTurn   func(context.Context, domain.SessionID, string) error
	PauseBoundary       func(context.Context, domain.SessionID, func() error) error
	PauseNotice         func(context.Context, domain.CooperativePause) error
	Store               Store
	Spawner             Spawner
	Messenger           Messenger
	InputGate           InputGate
	NativeSupported     func(domain.AgentHarness) bool
	Now                 func() time.Time
	Tick                time.Duration
	Log                 *slog.Logger
	RecoverNativeEvents func(context.Context) error
	Artifacts           func(context.Context, domain.SessionID) ([]domain.CoordinationArtifact, error)
	OnDispatchReleased  func(domain.ProjectID)
	HoldWork            func(context.Context, domain.CoordinationWork) (bool, error)
	// QueueNoticeGate serializes informational notice delivery with intent changes.
	QueueNoticeGate func(context.Context, domain.CoordinationWork) (func(), bool, error)
	Progress        func(context.Context, ProgressInput, domain.SessionRecord, domain.SessionRecord) (string, error)
}

// Service reconciles requested work and delivers its durable completion receipt.
type Service struct {
	DispatchGate   *dispatch.Gate
	d              Deps
	inFlight       sync.Map
	dispatchMu     sync.Mutex
	dispatchFlight map[string]map[domain.ProjectID]struct{}
	targetFlight   sync.Map
	wake           chan struct{}
}

// New constructs a coordinator; Start enables its bounded recovery loop.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Tick <= 0 {
		d.Tick = time.Second
	}
	if d.Log == nil {
		d.Log = slog.Default()
	}
	return &Service{d: d, wake: make(chan struct{}, 1), dispatchFlight: make(map[string]map[domain.ProjectID]struct{})}
}

// Submit reserves the callback first. A fast child can finish while this call
// is still returning and its durable outcome remains observable.
func (s *Service) SubmitWorkflowAgent(ctx context.Context, input Input) (domain.CoordinationWork, error) {
	spawn := input.Operation == "spawn" && input.Spawn != nil && input.Spawn.TaskParentID == input.CallerSessionID && input.Spawn.Mode == domain.SessionModeChat && !input.Spawn.DeferInitialPrompt
	follow := input.Operation == "send" && input.Spawn == nil && input.TargetSessionID != ""
	if (!spawn && !follow) || input.WorkflowGeneration <= 0 || !domain.WorkflowAgentRequest(input.RequestID) || len(input.AfterRequests) > 0 || input.PauseID != "" || input.ProducerMetadata != nil {
		return domain.CoordinationWork{}, domain.ErrCoordinationRequestConflict
	}
	input.workflowAgent = true
	return s.submit(ctx, input, "")
}

func (s *Service) Submit(ctx context.Context, input Input) (domain.CoordinationWork, error) {
	if input.Operation == "spawn" && input.Spawn != nil {
		spec := *input.Spawn
		kind := spec.Kind
		if kind == "" {
			kind = domain.KindWorker
		}
		choice, err := (workflow.Selection{Task: spec.TaskType, Ref: spec.WorkflowRef}).ForRoot(kind, spec.TaskParentID)
		if err != nil {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORKFLOW", err.Error(), nil)
		}
		if spec.WorkflowItem != "" && !provisionable(input) {
			return domain.CoordinationWork{}, domain.ErrCoordinationRequestConflict
		}
		if choice.Ref != "" {
			// Keep omission in the client fingerprint, including across an upgrade.
			// Only the private durable envelope carries the effective selection.
			return s.submit(ctx, input, choice.Ref)
		}
	}
	return s.submit(ctx, input, "")
}

// Keep the assignment fence private to the durable envelope. Public callers
// cannot request it and the legacy fingerprint is unchanged.
type launchEnvelope struct {
	Input
	Deferred bool `json:"workflowAssignment,omitempty"`
}

func (e launchEnvelope) unboundImplementation() bool {
	p := e.Spawn
	return p != nil && p.TaskParentID == "" && (p.Kind == "" || p.Kind == domain.KindWorker) && p.TaskType.WithDefault() == domain.TaskImplementation && (!e.Deferred || p.WorkflowRef == "")
}

func provisionable(in Input) bool {
	p := in.Spawn
	if p == nil || !p.DeferInitialPrompt || p.WorkflowRef == "" || p.TaskType.WithDefault() != domain.TaskImplementation && p.TaskType != domain.TaskPlanning {
		return false
	}
	return p.WorkflowItem == "" || p.WorkflowSnapshot != "" && in.RequestID == domain.WorkQueueLeadRequestID(p.WorkflowItem)
}

func (s *Service) submit(ctx context.Context, input Input, ref string) (domain.CoordinationWork, error) {
	deferred := ref != ""
	if domain.WorkflowAgentRequest(input.RequestID) != input.workflowAgent {
		return domain.CoordinationWork{}, domain.ErrCoordinationRequestConflict
	}
	if err := input.Purpose.Validate(); err != nil {
		return domain.CoordinationWork{}, apierr.Invalid("INVALID_MESSAGE_PURPOSE", err.Error(), nil)
	}
	if input.NotificationPolicy != "on-completion" {
		return domain.CoordinationWork{}, apierr.Invalid("NOTIFICATION_POLICY_REQUIRED", "Choose --notify on-completion or --notify none explicitly", nil)
	}
	if !domain.ValidCoordinationRequestID(input.RequestID) || input.CallerSessionID == "" {
		return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_REQUEST", "A caller session and safe request ID are required", nil)
	}
	if input.Operation == "spawn" {
		if input.Spawn == nil || input.TargetSessionID != "" {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_REQUEST", "Supply an ordinary spawn request", nil)
		}
		if input.Spawn.Kind != "" && input.Spawn.Kind != domain.KindWorker && input.Spawn.Kind != domain.KindOrchestrator {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_REQUEST", "Spawn a worker or orchestrator; additional task agents use taskParentId", nil)
		}
		if err := input.Spawn.TaskType.ValidateWorkflow(input.Spawn.WorkflowRef); err != nil {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORKFLOW", err.Error(), nil)
		}
		if input.Spawn.WorkflowRef != "" && (input.Spawn.TaskParentID != "" || input.Spawn.Kind == domain.KindOrchestrator) {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORKFLOW", "Select a root worker", nil)
		}
		if err := input.Spawn.TaskType.ValidateCreation(); err != nil {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil)
		}
		if err := input.Spawn.Review.Validate(input.Spawn.TaskType); err != nil {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_REVIEW_SETTINGS", err.Error(), nil)
		}
		if err := input.Spawn.TaskType.ValidateKind(input.Spawn.Kind); err != nil {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil)
		}
		if err := input.Spawn.TaskType.ValidateAutomation(input.Spawn.AutoReviewOverride != nil && *input.Spawn.AutoReviewOverride, false, false, false); err != nil {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil)
		}
		if _, err := domain.ParseSessionMode(string(input.Spawn.Mode)); err != nil || !input.Spawn.ApprovalMode.Valid() || !input.Spawn.RequestedOutput.Valid() {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_REQUEST", "Invalid interface, approval policy or requested output", nil)
		}
		input.Message = input.Spawn.Prompt
	} else if (input.Operation != "send" && input.Operation != "steer") || input.Spawn != nil || input.TargetSessionID == "" {
		return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_REQUEST", "Choose spawn, send or steer and its target", nil)
	}
	limit := 4096
	if input.Operation == "spawn" || input.workflowAgent {
		limit = MaxSpawnPromptBytes
		// The queue accepts a 100 KiB human brief, then adds its saved workflow
		// and attachment references. Reserve bounded space for that daemon-owned
		// context without increasing the public spawn/message limits.
		if m := input.ProducerMetadata; m != nil && m.SourceKind == domain.MessageSourceQueue &&
			m.Intent == domain.MessageIntentTaskStartRequest && m.WorkItemID != "" &&
			input.RequestID == domain.WorkQueueLeadRequestID(m.WorkItemID) {
			limit += 4096
		}
	}
	if strings.TrimSpace(input.Message) == "" || len(input.Message) > limit {
		return domain.CoordinationWork{}, apierr.Invalid("WORK_PROMPT_REQUIRED", "Completion notifications require a nonempty prompt within the command's size limit; use --notify none for an empty agent", nil)
	}
	if input.TargetSessionID == input.CallerSessionID {
		return domain.CoordinationWork{}, apierr.Invalid("WORK_SELF_TARGET", "Completion notifications require another target session", nil)
	}
	if len(input.AfterRequests) > 0 {
		if input.Operation != "send" || len(input.AfterRequests) > 16 {
			return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_JOIN", "A join requires a Chat summary target and 1–16 child requests", nil)
		}
		seen := map[string]bool{}
		for _, id := range input.AfterRequests {
			if !domain.ValidCoordinationRequestID(id) || domain.WorkflowAgentRequest(id) || id == input.RequestID || seen[id] {
				return domain.CoordinationWork{}, apierr.Invalid("INVALID_WORK_JOIN", "Join member IDs must be safe, distinct, and different from the join ID", nil)
			}
			seen[id] = true
		}
		sort.Strings(input.AfterRequests)
	}
	defaulted := deferred && input.Spawn != nil && input.Spawn.WorkflowRef == ""
	if deferred && !defaulted {
		spec := *input.Spawn
		spec.DeferInitialPrompt = true
		input.Spawn = &spec
	}
	payload, err := json.Marshal(launchEnvelope{input, deferred && !defaulted})
	if err != nil {
		return domain.CoordinationWork{}, err
	}
	hash := sha256.Sum256(payload)
	fingerprint := hex.EncodeToString(hash[:])
	// An exact retry is answered even when the caller has since been locked or
	// archived. It never authorizes new work and must not create a second child.
	if old, found, err := s.d.Store.GetCoordinationWork(ctx, input.RequestID); err != nil {
		return domain.CoordinationWork{}, err
	} else if found {
		if old.RequestHash != fingerprint || old.CallerSessionID != input.CallerSessionID {
			return domain.CoordinationWork{}, apierr.Conflict("WORK_REQUEST_ID_CONFLICT", domain.ErrCoordinationRequestConflict.Error(), nil)
		}
		return old, nil
	}
	if defaulted {
		spec := *input.Spawn
		spec.WorkflowRef = ref
		spec.DeferInitialPrompt = true
		input.Spawn = &spec
		payload, err = json.Marshal(launchEnvelope{input, true})
		if err != nil {
			return domain.CoordinationWork{}, err
		}
	}
	if s.d.RecoverNativeEvents != nil {
		if err := s.d.RecoverNativeEvents(ctx); err != nil {
			return domain.CoordinationWork{}, apierr.Unavailable("WORK_NATIVE_RECOVERY_PENDING", "Native receipts are still recovering; retry the same request ID")
		}
	}
	caller, err := s.requireSession(ctx, input.CallerSessionID)
	if err != nil {
		return domain.CoordinationWork{}, err
	}
	if !input.workflowAgent {
		if err := s.requireNativeProtocol(ctx, caller); err != nil {
			return domain.CoordinationWork{}, err
		}
	}
	var recipient *domain.MessageIdentity
	if input.TargetSessionID != "" {
		target, err := s.requireSession(ctx, input.TargetSessionID)
		if err != nil {
			return domain.CoordinationWork{}, err
		}
		identity := domain.SessionMessageIdentity(target)
		recipient = &identity
		if input.Operation == "steer" && domain.NormalizeSessionMode(target.Mode) != domain.SessionModeChat {
			return domain.CoordinationWork{}, apierr.Invalid("WORK_STEER_REQUIRES_CHAT", "Steering requires a Chat target; use a normal send for Terminal", nil)
		}
		if len(input.AfterRequests) > 0 && domain.NormalizeSessionMode(target.Mode) != domain.SessionModeChat {
			return domain.CoordinationWork{}, apierr.Invalid("WORK_JOIN_REQUIRES_CHAT", "Joined synthesis currently requires a Chat lead", nil)
		}
		if err := s.requireNativeProtocol(ctx, target); err != nil {
			return domain.CoordinationWork{}, err
		}
	}
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, domain.CoordinationWorkDeliveryID(input.RequestID), input.Purpose, domain.SessionMessageIdentity(caller))
	metadata.Sender = &metadata.Emitter
	if input.ProducerMetadata != nil {
		captured := *input.ProducerMetadata
		metadata = &captured
		if metadata.Sender != nil && metadata.Sender.SessionID == caller.ID {
			identity := domain.SessionMessageIdentity(caller)
			metadata.Sender = &identity
		}
	}
	metadata.RequestID = input.RequestID
	metadata.RelatedRequestIDs = input.AfterRequests
	if len(input.AfterRequests) > 0 {
		if metadata.Summary == "" {
			metadata.Summary = domain.BoundCoordinationText(input.Message, 279)
		}
		metadata.SourceKind = domain.MessageSourceJoin
		metadata.Emitter = domain.DaemonMessageIdentity()
		metadata.Sender = nil
		metadata.Intent = domain.MessageIntentRequest
	}
	if input.PauseID != "" {
		metadata.SourceKind = domain.MessageSourcePause
		metadata.Emitter = domain.DaemonMessageIdentity()
		metadata.Sender = nil
		metadata.Intent = domain.MessageIntentWorkflowFollowup
	}

	if input.Operation == "spawn" && input.Purpose.Intent == "" {
		metadata.Intent = domain.MessageIntentTaskStartRequest
	}
	metadata.Recipient = recipient
	wake := ""
	if input.workflowAgent {
		wake = "unavailable"
	}
	w, _, err := s.d.Store.ReserveCoordinationWork(ctx, domain.CoordinationWork{WorkflowGeneration: input.WorkflowGeneration, WakeState: wake, MessageMetadata: metadata, ID: input.RequestID,
		CallerSessionID: input.CallerSessionID, TargetSessionID: input.TargetSessionID, Operation: input.Operation,
		RequestHash: fingerprint, PayloadJSON: string(payload), CreatedAt: s.d.Now().UTC()})
	if err != nil {
		if errors.Is(err, domain.ErrCoordinationRequestConflict) {
			return domain.CoordinationWork{}, apierr.Conflict("WORK_REQUEST_ID_CONFLICT", "A join/member ID is already bound to different work", nil)
		}
		return domain.CoordinationWork{}, err
	}
	includeArtifacts := metadata.SourceKind != domain.MessageSourceQueue
	if deferred {
		if err := s.process(ctx, w.ID, nil, true); err != nil {
			return w, err
		}
		return s.get(ctx, w.ID, includeArtifacts)
	}
	defer s.Wake()
	if err := s.Process(ctx, w.ID); err != nil && ctx.Err() == nil {
		// The request is already durable. Return its handle with a retryable error
		// rather than telling a caller that nothing happened.
		return w, fmt.Errorf("work request %s is recorded; inspect or retry the same ID: %w", w.ID, err)
	}
	return s.get(ctx, w.ID, includeArtifacts)
}

// Get reads an existing request without waking any agent.
func (s *Service) Get(ctx context.Context, id string) (domain.CoordinationWork, error) {
	return s.get(ctx, id, true)
}

func (s *Service) get(ctx context.Context, id string, includeArtifacts bool) (domain.CoordinationWork, error) {
	w, found, err := s.d.Store.GetCoordinationWork(ctx, id)
	if err != nil {
		return domain.CoordinationWork{}, err
	}
	if !found {
		return domain.CoordinationWork{}, apierr.NotFound("WORK_REQUEST_NOT_FOUND", "Unknown work request")
	}
	return s.inspect(ctx, w, includeArtifacts)
}

// List reads a caller's requests without waking any agent.
func (s *Service) List(ctx context.Context, caller domain.SessionID, limit int) ([]domain.CoordinationWork, error) {
	rows, err := s.d.Store.ListCoordinationWorkByCaller(ctx, caller, limit)
	for i := range rows {
		if err != nil {
			break
		}
		rows[i], err = s.inspect(ctx, rows[i], true)
	}
	return rows, err
}

func (s *Service) requireSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	rec, found, err := s.d.Store.GetSession(ctx, id)
	if err != nil {
		return rec, err
	}
	if !found {
		return rec, apierr.NotFound("SESSION_NOT_FOUND", "Unknown session")
	}
	blocked, err := s.executionBlocked(ctx, rec)
	if err != nil {
		return rec, err
	}
	if blocked {
		return rec, apierr.Conflict("WORK_SESSION_READ_ONLY", "Unlock or restore the session before requesting new work", nil)
	}
	return rec, nil
}

func (s *Service) executionBlocked(ctx context.Context, rec domain.SessionRecord) (bool, error) {
	if rec.IsTerminated || rec.ExecutionBlocked() || (rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil) {
		return true, nil
	}
	if rec.TaskParentID == "" {
		return false, nil
	}
	parent, found, err := s.d.Store.GetSession(ctx, rec.TaskParentID)
	return !found || parent.IsTerminated || parent.ExecutionBlocked(), err
}

const nativeHooksRequired = "WORK_TERMINAL_HOOKS_REQUIRED"

func (s *Service) requireNativeProtocol(ctx context.Context, rec domain.SessionRecord) error {
	if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeTUI {
		return nil
	}
	if s.d.NativeSupported == nil || !s.d.NativeSupported(rec.Harness) {
		return apierr.Invalid("WORK_TERMINAL_UNSUPPORTED", "This harness cannot provide deterministic Terminal completion; use Chat or --notify none", nil)
	}
	ready, err := s.d.Store.CoordinationNativeProtocol(ctx, rec.ID, rec.Metadata.RuntimeLaunchID)
	if err != nil {
		return err
	}
	if !ready {
		return apierr.Conflict(nativeHooksRequired, "This Terminal has not acknowledged the completion protocol; explicitly relaunch it to load current hooks, or use --notify none", nil)
	}
	return nil
}

// Wake asks the recovery loop to inspect newly accepted work.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Start reconciles outstanding work until cancellation and reports shutdown.
func (s *Service) Start(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(s.d.Tick)
		defer ticker.Stop()
		for {
			if err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
				s.d.Log.Warn("coordination: reconcile pending work", "error", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-s.wake:
			case <-ticker.C:
			}
		}
	}()
	return done
}

// RunOnce inspects only outstanding requests. Touching checked rows prevents
// an older locked caller from starving other requests in bounded sweeps.
func (s *Service) RunOnce(ctx context.Context) error {
	if !s.DispatchGate.Enter() {
		return nil
	}
	defer s.DispatchGate.Leave()
	if s.d.RecoverNativeEvents != nil {
		if err := s.d.RecoverNativeEvents(ctx); err != nil {
			return err
		}
	}
	var failures []error
	if err := s.processPauses(ctx); err != nil {
		failures = append(failures, err)
	}
	const sweepLimit = 100
	rows, err := s.d.Store.ListOutstandingCoordinationWork(ctx, sweepLimit)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
	for _, w := range rows {
		if err := s.Process(ctx, w.ID); err != nil {
			failures = append(failures, err)
		}
		// Only a full page can leave another request waiting behind this
		// one. A shorter page needs no timestamp writes to rotate the queue.
		if len(rows) < sweepLimit {
			continue
		}
		if err := s.d.Store.TouchCoordinationWork(ctx, w.ID, s.d.Now().UTC()); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func workflowAgent(w domain.CoordinationWork) bool {
	return domain.WorkflowAgentRequest(w.ID)
}

// Admission gates new delivery, never receipt recovery. Chat commits the
// client message with the turn, so a missing message after restart proves
// that a revoked Chat dispatch did not reach the provider.
func (s *Service) admitAgent(ctx context.Context, w domain.CoordinationWork) (bool, error) {
	if !workflowAgent(w) || (w.Phase != "pending" && w.Phase != "dispatching") {
		return true, nil
	}
	if w.Phase == "dispatching" {
		if found, err := s.observeChat(ctx, w); err != nil || found {
			return false, err
		}
	}
	if s.d.AdmitWorkflowAgent == nil {
		return false, nil
	}
	err := s.d.AdmitWorkflowAgent(ctx, w)
	switch {
	case errors.Is(err, ErrAssignmentRevoked):
		if w.Phase == "dispatching" && w.TargetMode != domain.SessionModeChat {
			return false, s.finish(ctx, w, "delivery_unknown", "", "Assignment revoked after an uncertain delivery")
		}
		message := domain.WorkflowRefusalReason(err, "Workflow assignment revoked before delivery")
		return false, s.finish(ctx, w, "cancelled", "", message)
	case errors.Is(err, ErrDeliveryDeferred):
		return false, nil
	default:
		return err == nil, err
	}
}

// Process advances one request through existing session and delivery boundaries.
func (s *Service) Process(ctx context.Context, id string) error {
	return s.process(ctx, id, nil, false)
}
func (s *Service) process(ctx context.Context, id string, assignment *domain.CoordinationWork, provisionOnly bool, extra ...string) error {
	if !s.DispatchGate.Enter() {
		return dispatch.ErrPaused
	}
	defer s.DispatchGate.Leave()
	if _, busy := s.inFlight.LoadOrStore(id, struct{}{}); busy {
		return nil
	}
	defer s.inFlight.Delete(id)
	// Only an actual callback or explicit inspection needs artifact references.
	w, err := s.get(ctx, id, false)
	if err != nil {
		return err
	}
	// A saved continuation owns the receipt in either session mode.
	// Only Chat can also recover a committed turn by its delivery ID.
	if w.BlockedReason != "" {
		if linked, err := s.forwardContinuation(ctx, w); err != nil || linked {
			return err
		}
		if w.TargetMode == domain.SessionModeChat && w.TargetSessionID != "" && (w.Phase == "dispatching" || w.Phase == "running") {
			_, err = s.observeChat(ctx, w)
		}
		return err
	}
	if assignment != nil && (w.Phase != "pending" || w.RequestHash != assignment.RequestHash || w.TargetSessionID != assignment.TargetSessionID) {
		return domain.ErrCoordinationRequestConflict
	}
	if s.d.QueueNoticeGate != nil {
		release, current, err := s.d.QueueNoticeGate(ctx, w)
		if errors.Is(err, ErrDeliveryDeferred) {
			// A pending reminder survives a temporary hold. Recover an
			// existing acceptance without submitting anything new.
			return s.observeHeldQueueWork(ctx, w)
		}
		if err != nil {
			return err
		}
		defer release()
		if !current {
			// Supersession retires only this informational delivery; the ordinary
			// queue cancellation hold deliberately remains in force.
			outcome := "cancelled"
			if w.Phase == "dispatching" {
				if observed, err := s.observeChat(ctx, w); err != nil || observed {
					return err
				}
				if w.TargetMode == domain.SessionModeTUI {
					outcome = "delivery_unknown"
				}
			}
			return s.d.Store.FinishCoordinationWork(ctx, w.ID, outcome, "", "Queue state notice superseded before delivery", s.d.Now().UTC())
		}
	}
	if admitted, err := s.admitAgent(ctx, w); err != nil || !admitted {
		return err
	}
	if s.d.HoldWork != nil {
		held, err := s.d.HoldWork(ctx, w)
		if err != nil {
			return err
		}
		if held {
			if domain.WorkQueueRecoveryInput(w) || w.Operation == "spawn" && strings.HasPrefix(w.ID, domain.WorkQueueLeadRequestID("")) {
				return s.observeHeldQueueWork(ctx, w)
			}
			// A hold fences delivery and paused lead continuations. It need
			// not prevent recording an orchestrator notice's exact result.
			if _, notice := domain.WorkQueueAttentionItem(w); notice && w.Phase != "finished" {
				return s.d.Store.ReconcileWorkQueueAttention(ctx, w.ID, s.d.Now().UTC())
			}
			return nil
		}
	}
	if linked, err := s.forwardContinuation(ctx, w); err != nil || linked {
		return err
	}
	if w.Operation == "spawn" && (w.Phase == "pending" || w.Phase == "dispatching") {
		var envelope launchEnvelope
		if err := json.Unmarshal([]byte(w.PayloadJSON), &envelope); err != nil {
			return err
		}
		if envelope.unboundImplementation() {
			// A pre-cutover dispatch may already have reached the provider.
			// Accept only a positive receipt, never issue another input.
			if w.Phase == "dispatching" {
				if observed, err := s.observeChat(ctx, w); err != nil || observed {
					return err
				}
				return s.finish(ctx, w, "delivery_unknown", "", "Inspect the original Implementation request before continuing")
			}
			return s.finish(ctx, w, "failed", "", "Inspect the pre-upgrade Implementation request before starting new work")
		}
		if envelope.Deferred && assignment == nil && !provisionOnly {
			if w.TargetSessionID == "" && envelope.Spawn != nil && envelope.Spawn.WorkflowItem == "" && envelope.Spawn.WorkflowRef != "" {
				provisionOnly = true
			} else {
				return s.observeDeferred(ctx, w)
			}
		}
		if !envelope.Deferred && (assignment != nil || provisionOnly) {
			return domain.ErrCoordinationRequestConflict
		}
	}
	if provisionOnly && (w.Operation != "spawn" || w.Phase != "pending" || w.TargetSessionID != "") {
		return domain.ErrCoordinationRequestConflict
	}
	if w.Phase == "finished" {
		return s.deliverWake(ctx, w)
	}
	if w.Phase == "running" {
		return s.observe(ctx, w)
	}
	if queueProgress(w) {
		return s.recordQueueProgress(ctx, w)
	}
	if w.Operation == "spawn" && w.TargetSessionID == "" {
		child, found, err := s.d.Store.GetSessionByClientRequestID(ctx, domain.CoordinationWorkDeliveryID(w.ID))
		if err != nil {
			return err
		}
		if found {
			if child.ClientRequestHash != w.RequestHash {
				return domain.ErrCoordinationRequestConflict
			}
			if _, err := s.d.Store.SetCoordinationTarget(ctx, w.ID, child.ID, domain.NormalizeSessionMode(child.Mode), s.d.Now().UTC()); err != nil {
				return err
			}
			w, err = s.Get(ctx, w.ID)
			if err != nil {
				return err
			}
			if !child.ClientRequestCommitted {
				return s.finish(ctx, w, "failed", "", "Session creation was interrupted before launch was committed; inspect the retained session before requesting new work")
			}
		}
	}
	caller, found, err := s.d.Store.GetSession(ctx, w.CallerSessionID)
	if err != nil {
		return err
	}
	blocked, err := s.executionBlocked(ctx, caller)
	if err != nil {
		return err
	}
	if !found || blocked {
		return s.blockedDispatch(ctx, w, caller, "Caller stopped or became read-only before dispatch")
	}
	if s.d.InputGate != nil && (w.CallerSessionID != w.TargetSessionID || w.WakeState != "unavailable") {
		release, admitted := s.d.InputGate.AcquireSessionInput(caller.ID)
		if !admitted {
			return nil
		}
		defer release()
	}
	var input Input
	if err := json.Unmarshal([]byte(w.PayloadJSON), &input); err != nil {
		return err
	}
	if len(input.AfterRequests) > 0 {
		ready, err := s.prepareJoin(ctx, w, &input)
		if err != nil || !ready {
			return err
		}
	}
	// Publish delivery ownership before the final Stop/cancel checks for both
	// new and retained targets. Receipt-only processing returned above and must
	// not make a paused queue wait on an unrelated observation.
	s.dispatchMu.Lock()
	s.dispatchFlight[id] = nil
	s.dispatchMu.Unlock()
	defer s.releaseDispatch(id)
	if w.TargetSessionID == "" {
		if input.Spawn == nil {
			return s.finish(ctx, w, "failed", "", "Missing spawn request")
		}
		if provisionOnly && !provisionable(input) {
			return domain.ErrCoordinationRequestConflict
		}
		cfg := input.Spawn.config(w.CallerSessionID, w.ID, w.RequestHash)
		// Pending queue requests may predate memory normalization. Keep the
		// saved envelope and fingerprint intact when resuming dispatch.
		queueLead := input.Spawn.QueueGroupID != "" || (w.MessageMetadata != nil && w.MessageMetadata.SourceKind == domain.MessageSourceQueue)
		if queueLead && !cfg.Harness.SupportsAOMemories() {
			cfg.UseMemoriesOverride = new(false)
		}
		cfg.PinNewSessionAccount = workflowAgent(w)
		if s.d.HoldWork != nil {
			held, err := s.d.HoldWork(ctx, w)
			if err != nil || held {
				return err
			}
		}
		child, _, _, err := s.d.Spawner.Spawn(ctx, cfg)
		if err != nil {
			if input.Spawn.QueueGroupID != "" && s.d.HoldWork != nil {
				if held, checkErr := s.d.HoldWork(ctx, w); checkErr != nil || held {
					return checkErr
				}
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			current, found, readErr := s.d.Store.GetCoordinationWork(ctx, w.ID)
			if readErr != nil {
				return readErr
			}
			if found && (current.Phase == "running" || current.Phase == "finished") {
				// A native prompt may already be admitted even if subsequent
				// startup confirmation fails. Its exact turn owns the outcome.
				return nil
			}
			if found && current.Phase == "dispatching" && current.TargetMode == domain.SessionModeTUI {
				return s.finish(ctx, current, "delivery_unknown", "", "Native launch confirmation failed after its prompt intent was recorded; it was not replayed. "+err.Error())
			}
			return s.finish(ctx, w, "failed", "", err.Error())
		}
		if child.ID == w.CallerSessionID {
			return s.finish(ctx, w, "failed", "", "Spawn resolved to the caller itself")
		}
		if _, err := s.d.Store.SetCoordinationTarget(ctx, w.ID, child.ID, domain.NormalizeSessionMode(child.Mode), s.d.Now().UTC()); err != nil {
			return err
		}
		w, err = s.Get(ctx, w.ID)
		if err != nil {
			return err
		}
		if w.Phase != "pending" {
			// Native argv delivery was bound before Runtime.Create. Its hooks
			// may already have accepted or finished it while Spawn returned.
			return nil
		}
	}
	if provisionOnly {
		return nil
	}
	if _, busy := s.targetFlight.LoadOrStore(w.TargetSessionID, struct{}{}); busy {
		return nil
	}
	defer s.targetFlight.Delete(w.TargetSessionID)
	if admitted, err := s.admitAgent(ctx, w); err != nil || !admitted {
		return err
	}
	if s.d.HoldWork != nil {
		held, err := s.d.HoldWork(ctx, w)
		if err != nil || held {
			return err
		}
	}
	if assignment != nil && len(extra) == 1 {
		input.Message += extra[0]
	}
	return s.dispatch(ctx, w, input)
}

func (s *Service) dispatch(ctx context.Context, w domain.CoordinationWork, input Input) error {
	if w.BlockedReason != "" {
		return domain.ErrCoordinationRequestConflict
	}
	sender := w.CallerSessionID
	if input.PauseID != "" && w.Phase == "pending" {
		p, err := s.GetPause(ctx, input.PauseID)
		if err != nil {
			return err
		}
		valid := input.PauseStage == "request" && p.State == "requested" || input.PauseStage == "ready" && p.State == "paused" || input.PauseStage == "resume" && p.State == "resuming" || input.PauseStage == "cancel" && p.State == "cancelled"
		if !valid {
			return s.finish(ctx, w, "cancelled", "", "Pause transition superseded before delivery")
		}
	}
	if input.PauseStage == "ready" && input.PauseID != "" {
		p, err := s.GetPause(ctx, input.PauseID)
		if err != nil {
			return err
		}
		sender = p.TargetSessionID
	}
	if store, ok := s.d.Store.(interface {
		CooperativePauseInputHeld(context.Context, domain.SessionID, string) (bool, error)
	}); ok {
		held, err := store.CooperativePauseInputHeld(ctx, w.TargetSessionID, domain.CoordinationWorkDeliveryID(w.ID))
		if err != nil || held {
			return err
		}
	}
	target, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID)
	if err != nil {
		return err
	}
	blocked, err := s.executionBlocked(ctx, target)
	if err != nil {
		return err
	}
	if !found || blocked {
		return s.blockedDispatch(ctx, w, target, "Target stopped or became read-only before accepting the request")
	}
	if target.ProvisionState.IsProvisioning() {
		return nil
	}
	if target.ProvisionState == domain.SessionProvisionFailed {
		return s.finish(ctx, w, "failed", "", "Target session could not finish starting")
	}
	mode := domain.NormalizeSessionMode(target.Mode)
	if workflowAgent(w) && (mode != domain.SessionModeChat || target.TaskParentID != w.CallerSessionID || target.Kind != domain.KindTaskAgent) {
		return s.finish(ctx, w, "cancelled", "", "Workflow task agent changed before delivery")
	}
	recovering := w.Phase == "dispatching"
	if recovering {
		if found, err := s.observeChat(ctx, w); err != nil || found {
			return err
		}
		if w.TargetMode != domain.SessionModeChat || mode != domain.SessionModeChat {
			if w.Operation == "spawn" && w.TargetLaunchID != "" && w.TargetLaunchID == target.Metadata.RuntimeLaunchID && w.DispatchStartedAt != nil &&
				s.d.Now().Sub(*w.DispatchStartedAt) < 30*time.Second && target.Activity.State != domain.ActivityExited {
				// Native argv delivery is already reserved. Let the managed hook
				// report admission; never type the opening prompt a second time.
				return nil
			}
			return s.finish(ctx, w, "delivery_unknown", "", "Daemon restarted after a Terminal write without durable native acceptance; the message was not resent")
		}
	}
	if mode == domain.SessionModeTUI {
		if target.Activity.State == domain.ActivityActive || target.Activity.State == domain.ActivityBlocked {
			return nil
		}
		if err := s.requireNativeProtocol(ctx, target); err != nil {
			if waitForNativeProtocol(w, target, s.d.Now(), err) {
				return nil
			}
			return s.finish(ctx, w, "failed", "", err.Error())
		}
	}
	if target.Activity.State == domain.ActivityExited && target.HibernatedAt == nil {
		return s.finish(ctx, w, "failed", "", "Target controller stopped before accepting the request")
	}
	if !recovering {
		started, err := s.d.Store.BeginCoordinationDispatch(ctx, w.ID, mode, target.Metadata.RuntimeLaunchID, s.d.Now().UTC())
		if err != nil || !started {
			return err
		}
	} else if _, notice := domain.WorkQueueAttentionItem(w); notice || domain.WorkQueueMissingPRReminder(w) {
		admitted, err := s.d.Store.AdmitQueueAttentionRecovery(ctx, w.ID, w.TargetSessionID)
		if err != nil || !admitted {
			return err
		}
	}
	key := domain.CoordinationWorkDeliveryID(w.ID)
	if w.Operation == "steer" {
		turnID, err := s.d.Messenger.Steer(ctx, target.ID, input.Message, key, sender, recovering, w.MessageMetadata)
		if err != nil {
			return s.dispatchError(ctx, w, mode, err)
		}
		return s.d.Store.AcceptCoordinationChatTurn(ctx, w.ID, turnID, s.d.Now().UTC())
	}
	err = s.d.Messenger.Submit(ctx, target.ID, input.Message, key, sender, w.MessageMetadata)
	if err != nil {
		return s.dispatchError(ctx, w, mode, err)
	}
	if mode == domain.SessionModeChat {
		_, err := s.observeChat(ctx, w)
		return err
	}
	// The native hook committed running/completed state in the same transaction
	// as semantic acceptance. Never overwrite a fast native completion here.
	return nil
}

func waitForNativeProtocol(w domain.CoordinationWork, target domain.SessionRecord, now time.Time, err error) bool {
	const grace = 30 * time.Second
	if (w.Operation == "spawn" && now.Sub(target.CreatedAt) < grace) ||
		(w.WakeState == "unavailable" && now.Sub(w.CreatedAt) < grace) {
		return true
	}
	var failure *apierr.Error
	if !errors.As(err, &failure) || failure.Code != nativeHooksRequired {
		return false
	}
	// MarkSpawned seeds the idle timestamp and clears FirstSignalAt on each
	// launch. Only this initial idle state can extend a never-sent alert's
	// wait. Later activity and receipt updates must not restart the timer.
	_, notice := domain.WorkQueueAttentionItem(w)
	return notice && w.Phase == "pending" && w.DispatchStartedAt == nil && w.TargetLaunchID == "" &&
		target.Kind == domain.KindOrchestrator && target.Metadata.RuntimeLaunchID != "" &&
		target.Activity.State == domain.ActivityIdle && target.FirstSignalAt.IsZero() &&
		now.Sub(target.Activity.LastActivityAt) < grace
}

func (s *Service) blockedDispatch(ctx context.Context, w domain.CoordinationWork, rec domain.SessionRecord, message string) error {
	// A supervisor can stop between reservation and either dispatch check.
	// Keep the same notice for resume and observe any prior Chat acceptance.
	if _, notice := domain.WorkQueueAttentionItem(w); notice && rec.Kind == domain.KindOrchestrator &&
		!rec.IsTerminated && rec.Activity.State == domain.ActivityExited && rec.HibernatedAt == nil {
		return s.d.Store.ReconcileWorkQueueAttention(ctx, w.ID, s.d.Now().UTC())
	}
	return s.finish(ctx, w, "cancelled", "", message)
}

func (s *Service) dispatchError(ctx context.Context, w domain.CoordinationWork, mode domain.SessionMode, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if found, lookupErr := s.observeChat(ctx, w); lookupErr != nil || found {
		return lookupErr
	}
	current, lookupErr := s.Get(ctx, w.ID)
	if lookupErr != nil {
		return lookupErr
	}
	if current.Phase == "running" || current.Phase == "finished" {
		// Durable acceptance/completion is stronger than a transport error.
		return nil
	}
	if errors.Is(err, ErrDeliveryDeferred) {
		return s.d.Store.DeferCoordinationDispatch(ctx, w.ID, s.d.Now().UTC())
	}
	if errors.Is(err, ErrDeliveryUncertain) {
		if workflowAgent(w) {
			return s.finish(ctx, w, "delivery_unknown", "", "Workflow delivery unconfirmed. Inspect the original conversation.")
		}
		if mode == domain.SessionModeChat && w.Operation != "steer" {
			return err
		}
		return s.finish(ctx, w, "delivery_unknown", "", err.Error())
	}
	return s.finish(ctx, w, "failed", "", err.Error())
}

func (s *Service) observe(ctx context.Context, w domain.CoordinationWork) error {
	if found, err := s.observeChat(ctx, w); err != nil || found {
		return err
	}
	target, found, err := s.d.Store.GetSession(ctx, w.TargetSessionID)
	if err != nil {
		return err
	}
	if !found || target.IsTerminated || (target.ExecutionBlocked() && !target.TaskAgentStopPending) {
		return s.finish(ctx, w, "cancelled", "", "Target was stopped before a completed turn was recorded")
	}
	if w.TargetMode == domain.SessionModeTUI && (target.Activity.State == domain.ActivityExited || target.Metadata.RuntimeLaunchID != w.TargetLaunchID) {
		return s.finish(ctx, w, "failed", "", "Native controller ended or was replaced before a matching turn end was recorded")
	}
	return nil
}

func (s *Service) observeChat(ctx context.Context, w domain.CoordinationWork) (bool, error) {
	var turn domain.ConversationTurn
	var excerpt string
	var found bool
	var err error
	if w.TargetTurnID != "" {
		turn, excerpt, found, err = s.d.Store.CoordinationChatTurnByID(ctx, w.TargetSessionID, w.TargetTurnID)
	} else {
		turn, excerpt, found, err = s.d.Store.CoordinationChatTurn(ctx, w.TargetSessionID, domain.CoordinationWorkDeliveryID(w.ID))
	}
	if err != nil || !found {
		return found, err
	}
	if w.Phase != "running" {
		if err := s.d.Store.AcceptCoordinationChatTurn(ctx, w.ID, turn.ID, s.d.Now().UTC()); err != nil {
			return true, err
		}
	}
	// Chat can accept a workflow message while asleep, then defer the
	// first send. Revisit the exact queued turn on normal receipt sweeps.
	if workflowAgent(w) && w.Phase == "running" && w.BlockedReason == "" && turn.State == domain.TurnStateQueued &&
		turn.ID == w.TargetTurnID && s.d.DrainWorkflowTurn != nil {
		return true, s.d.DrainWorkflowTurn(ctx, w.TargetSessionID, turn.ID)
	}
	if outcome, message := domain.CoordinationChatOutcome(turn); outcome != "" {
		return true, s.finish(ctx, w, outcome, excerpt, message)
	}
	return true, nil
}

func (s *Service) finish(ctx context.Context, w domain.CoordinationWork, outcome, excerpt, message string) error {
	if (outcome == "interrupted" || outcome == "cancelled") && s.d.HoldWork != nil {
		held, err := s.d.HoldWork(ctx, w)
		if err != nil || held {
			return err
		}
	}
	return s.d.Store.FinishCoordinationWork(ctx, w.ID, outcome, excerpt, message, s.d.Now().UTC())
}

// A crash may leave a committed turn or callback behind the queue hold.
// Observe exact receipts only. In particular, never submit on a miss.
func (s *Service) observeHeldQueueWork(ctx context.Context, w domain.CoordinationWork) error {
	if w.Operation == "spawn" {
		var envelope launchEnvelope
		if err := json.Unmarshal([]byte(w.PayloadJSON), &envelope); err != nil {
			return err
		}
		if !envelope.unboundImplementation() {
			return nil
		}
		if w.Phase == "finished" {
			_, err := s.wakeRecipient(ctx, w)
			return err
		}
	}
	// A saved continuation owns the result even while the original
	// interrupted turn remains held.
	if linked, err := s.forwardContinuation(ctx, w); err != nil || linked {
		return err
	}
	if w.TargetMode == domain.SessionModeChat && w.TargetSessionID != "" &&
		(w.Phase == "dispatching" || w.Phase == "running") && !workflowAgent(w) {
		_, err := s.observeChat(ctx, w)
		return err
	}
	return nil
}

// wakeRecipient settles already accepted or superseded callbacks without
// starting delivery. A remaining recipient still needs dispatch authorization.
func (s *Service) wakeRecipient(ctx context.Context, w domain.CoordinationWork) (*domain.SessionRecord, error) {
	if store, ok := s.d.Store.(PauseStore); ok {
		consumed, err := store.CooperativePauseConsumesCompletion(ctx, w.CallerSessionID, w.TargetSessionID, w.TargetTurnID)
		if err != nil {
			return nil, err
		}
		if consumed {
			return nil, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Replaced by correlated checkpoint pause notice", s.d.Now().UTC())
		}
	}
	if w.WakeState != "pending" && w.WakeState != "dispatching" {
		return nil, nil
	}
	if _, _, joined, err := s.d.Store.CoordinationJoinForMember(ctx, w.ID); err != nil {
		return nil, err
	} else if joined {
		return nil, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "accepted", "", s.d.Now().UTC())
	}
	caller, found, err := s.d.Store.GetSession(ctx, w.CallerSessionID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Caller session was deleted", s.d.Now().UTC())
	}
	if _, _, accepted, err := s.d.Store.CoordinationChatTurn(ctx, caller.ID, domain.CoordinationWakeDeliveryID(w.ID)); err != nil {
		return nil, err
	} else if accepted {
		// This queue acceptance is durable even if the caller subsequently
		// changed interface, stopped, or withdrew the queued message.
		return nil, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "accepted", "", s.d.Now().UTC())
	}
	if w.Operation == "spawn" {
		var envelope launchEnvelope
		if err := json.Unmarshal([]byte(w.PayloadJSON), &envelope); err != nil {
			return nil, err
		}
		if envelope.unboundImplementation() && (w.AcceptedAt == nil || w.Outcome == "delivery_unknown" || strings.HasPrefix(w.ID, domain.WorkQueueLeadRequestID(""))) {
			return nil, s.d.Store.SetCoordinationWakeState(ctx, w.ID, "unavailable", "Inspect the pre-upgrade Implementation receipt before continuing", s.d.Now().UTC())
		}
	}
	return &caller, nil
}

func (s *Service) deliverWake(ctx context.Context, w domain.CoordinationWork) error {
	recipient, err := s.wakeRecipient(ctx, w)
	if err != nil || recipient == nil {
		return err
	}
	caller := *recipient
	if passiveQueueResult(w) && (w.WakeState == "pending" || domain.NormalizeSessionMode(caller.Mode) == domain.SessionModeChat) {
		return s.recordQueueResult(ctx, w, caller)
	}
	blocked, err := s.executionBlocked(ctx, caller)
	if err != nil {
		return err
	}
	if blocked || caller.Activity.State == domain.ActivityBlocked ||
		(caller.Activity.State == domain.ActivityExited && caller.HibernatedAt == nil) {
		return nil
	}
	if domain.NormalizeSessionMode(caller.Mode) == domain.SessionModeTUI {
		if caller.Activity.State == domain.ActivityActive {
			return nil
		}
		if err := s.requireNativeProtocol(ctx, caller); err != nil {
			return nil
		}
		if w.WakeState == "dispatching" {
			return s.d.Store.SetCoordinationWakeState(ctx, w.ID, "delivery_unknown", "Daemon restarted after writing the wakeup without native acceptance; it was not resent", s.d.Now().UTC())
		}
	}
	if _, busy := s.targetFlight.LoadOrStore(caller.ID, struct{}{}); busy {
		return nil
	}
	defer s.targetFlight.Delete(caller.ID)
	if w.WakeState == "pending" {
		started, err := s.d.Store.BeginCoordinationWake(ctx, w.ID, s.d.Now().UTC())
		if err != nil || !started {
			return err
		}
	}
	if s.d.Artifacts != nil {
		w.Artifacts, err = s.d.Artifacts(ctx, w.TargetSessionID)
		if err != nil {
			return err
		}
	}
	err = s.d.Messenger.Submit(ctx, caller.ID, completionMessage(w), domain.CoordinationWakeDeliveryID(w.ID), w.TargetSessionID, s.resultMetadata(ctx, w))
	if err == nil {
		return s.d.Store.SetCoordinationWakeState(ctx, w.ID, "accepted", "", s.d.Now().UTC())
	}
	if errors.Is(err, ErrDeliveryDeferred) {
		return s.d.Store.SetCoordinationWakeState(ctx, w.ID, "pending", err.Error(), s.d.Now().UTC())
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if domain.NormalizeSessionMode(caller.Mode) == domain.SessionModeTUI {
		return s.d.Store.SetCoordinationWakeState(ctx, w.ID, "delivery_unknown", err.Error(), s.d.Now().UTC())
	}
	return s.d.Store.SetCoordinationWakeState(ctx, w.ID, "pending", err.Error(), s.d.Now().UTC())
}

func completionMessage(w domain.CoordinationWork) string {
	message := fmt.Sprintf("[AO completion] Request %s\nAgent/session: %s\nRequested turn outcome: %s. This records the requested turn ending, not completion of the wider task or PR.", w.ID, w.TargetSessionID, w.Outcome)
	if len(w.AfterRequests) > 0 {
		message = fmt.Sprintf("[AO assignment result] Join %s\nLead/session: %s\nThe selected child requests and this requested synthesis turn have ended. Synthesis outcome: %s. Inspect the result for child failures; this does not assert PR/task lifecycle completion.", w.ID, w.TargetSessionID, w.Outcome)
	}
	for _, dependency := range w.Dependencies {
		if dependency.Outcome != "completed" {
			message += fmt.Sprintf("\nChild %s: %s (%s)", dependency.RequestID, dependency.Outcome, dependency.SessionID)
		}
	}
	if w.ErrorMessage != "" {
		message += "\nDetails: " + domain.BoundCoordinationText(w.ErrorMessage, 1000)
	}
	if w.ResultExcerpt != "" {
		message += "\nResponse excerpt:\n" + domain.BoundCoordinationText(w.ResultExcerpt, 1600)
	}
	if w.TargetSessionID != "" {
		message += fmt.Sprintf("\nRead exact final result: ao work result %s", w.ID)
		for _, artifact := range w.Artifacts {
			message += fmt.Sprintf("\nArtifact: [%s](%s)", domain.BoundCoordinationText(artifact.Path, 200), artifact.Href)
		}
	}
	if w.Outcome == "failed" || w.Outcome == "delivery_unknown" {
		message += "\nApplication failures require human intervention. Do not diagnose or delegate diagnosis of Orchestrator, daemon, reviewer, harness or transport failures; do not send diagnostic work to the task lead. The daemon owns bounded automatic recovery."
	}
	message += "\nNo acknowledgement or status check is needed. This callback queues behind active work. Normal send wakes the model even with --notify none; send only actionable new work."
	return message
}

// AssignProvisioned only dispatches a bound launch. It may neither provision
// another worker nor process a completion callback on behalf of this command.
func (s *Service) AssignProvisioned(ctx context.Context, item domain.WorkQueueItem) error {
	return s.AssignBound(ctx, domain.WorkQueueLeadRequestID(item.ID), item.OrchestratorID, item.LeadSessionID)
}
func (s *Service) AssignBound(ctx context.Context, key string, caller, lead domain.SessionID) error {
	return s.AssignWithInputs(ctx, key, caller, lead, "")
}
func (s *Service) AssignWithInputs(ctx context.Context, key string, caller, lead domain.SessionID, extra string) error {
	work, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	if work.Operation != "spawn" || caller != "" && work.CallerSessionID != caller || work.TargetSessionID == "" || work.TargetSessionID != lead || work.Phase != "pending" {
		return domain.ErrCoordinationRequestConflict
	}
	return s.process(ctx, key, &work, false, extra)
}

// ProvisionLead stops at the durable target binding. It never acknowledges
// delivery. The request retains its original queue ID and composed prompt.
func (s *Service) ProvisionLead(ctx context.Context, item string) error {
	return s.process(ctx, domain.WorkQueueLeadRequestID(item), nil, true)
}

// ReconcileProvisioned looks up the original Chat receipt only. It cannot
// provision, submit, complete a callback or replay a Terminal input.
func (s *Service) ReconcileProvisioned(ctx context.Context, item string, lead domain.SessionID) error {
	return s.ReconcileBound(ctx, domain.WorkQueueLeadRequestID(item), lead)
}
func (s *Service) ReconcileBound(ctx context.Context, key string, lead domain.SessionID) error {
	w, err := s.Get(ctx, key)
	if err != nil {
		return err
	}
	var envelope launchEnvelope
	if w.Operation != "spawn" || w.TargetSessionID != lead || json.Unmarshal([]byte(w.PayloadJSON), &envelope) != nil || !envelope.Deferred {
		return domain.ErrCoordinationRequestConflict
	}
	return s.observeDeferred(ctx, w)
}

func (s *Service) observeDeferred(ctx context.Context, w domain.CoordinationWork) error {
	if w.Phase != "dispatching" || w.TargetMode != domain.SessionModeChat || w.TargetSessionID == "" {
		return nil
	}
	turn, _, found, err := s.d.Store.CoordinationChatTurn(ctx, w.TargetSessionID, domain.CoordinationWorkDeliveryID(w.ID))
	if err != nil || !found {
		return err
	}
	return s.d.Store.AcceptCoordinationChatTurn(ctx, w.ID, turn.ID, s.d.Now().UTC())
}

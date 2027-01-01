package automation

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

const (
	maxDisplayNameRunes = 120
	maxPromptBytes      = 4096
)

// Store is the persistence surface needed for definition management.
type Store interface {
	GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
	CreateAutomation(context.Context, domain.Automation) (domain.Automation, error)
	GetAutomation(context.Context, domain.AutomationID) (domain.Automation, bool, error)
	ListAutomations(context.Context, domain.AutomationFilter) (domain.AutomationPage, error)
	UpdateAutomation(context.Context, domain.Automation, *time.Time) (domain.Automation, bool, error)
	ListAutomationVersions(context.Context, domain.AutomationID, int64, int64) (domain.AutomationVersionPage, error)
	DeleteAutomation(context.Context, domain.AutomationID) (bool, error)
	ListAutomationRuns(context.Context, domain.AutomationRunFilter) (domain.AutomationRunPage, error)
	ListLatestAutomationRuns(context.Context, []domain.AutomationID) (map[domain.AutomationID]domain.AutomationRun, error)
}

// Deps are the automation service's injectable dependencies.
type Deps struct {
	HostID string
	// MergeReader binds the local merge journal to a registered repository.
	MergeReader func(string) EventReader
	// ProjectReaders bind a host adapter to the selected source project.
	ProjectReaders map[string]func(scope string) EventReader
	Readers        []EventReader
	Agents         AgentSettings
	Store          Store
	// Spawner is the existing daemon session service; automations do not add a
	// second launch path.
	Spawner SessionSpawner
	Clock   func() time.Time
	NewID   func() string
}

// Service owns automation validation and scheduling behavior.
type Service struct {
	hostID          string
	mergeReader     func(string) EventReader
	projectReaders  map[string]func(string) EventReader
	sources         map[string]registeredSource
	stopping        sync.Map
	projectLaunches sync.Map // AutomationRunID to completion channel for synchronous project dispatch
	agents          AgentSettings
	DispatchGate    *dispatch.Gate
	store           Store
	spawner         SessionSpawner
	clock           func() time.Time
	newID           func() string
}

// New constructs the daemon-owned automation service.
func New(deps Deps) *Service {
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	if deps.NewID == nil {
		deps.NewID = uuid.NewString
	}
	return &Service{hostID: deps.HostID, mergeReader: deps.MergeReader, projectReaders: deps.ProjectReaders, sources: registerSources(deps.Readers), agents: deps.Agents, store: deps.Store, spawner: deps.Spawner, clock: deps.Clock, newID: deps.NewID}
}

// CreateInput is the validated user intent for one recurring definition.
type CreateInput struct {
	DraftGrant           *domain.AutomationDraftGrant `json:",omitempty"`
	Trigger              *domain.AutomationTrigger    `json:",omitempty"`
	ContinueConversation bool                         `json:",omitempty"`
	CompactAfterSuccess  bool                         `json:",omitempty"`
	CheckpointName       string                       `json:",omitempty"`

	ApprovalMode domain.PermissionMode
	UseMemories  bool
	MemoryScope  string
	Target       string
	AccountID    string
	RequestID    string
	ProjectID    domain.ProjectID
	DisplayName  string
	Prompt       string
	TemplateID   string
	UseCase      string
	Kind         domain.SessionKind
	Harness      domain.AgentHarness
	Model        string
	Mode         string
	Effort       string
	RRule        string
	Cron         string
	Timezone     string
	Enabled      *bool
}

// UpdateInput distinguishes omitted fields from explicit false/empty values.
// Supplying either schedule source replaces the schedule atomically.
type UpdateInput struct {
	DraftGrant                  *domain.AutomationDraftGrant `json:",omitempty"`
	RevokeDraftGrant            bool                         `json:",omitempty"`
	Trigger                     *domain.AutomationTrigger    `json:",omitempty"`
	Target                      *string                      `json:",omitempty"`
	ProjectID                   *string                      `json:",omitempty"`
	ContinueConversation        *bool                        `json:",omitempty"`
	CompactAfterSuccess         *bool                        `json:",omitempty"`
	CheckpointName              *string                      `json:",omitempty"`
	ConfirmCheckpointGeneration *int64                       `json:",omitempty"`

	ApprovalMode     *domain.PermissionMode
	UseMemories      *bool
	MemoryScope      *string
	RequestID        string
	AccountID        *string
	ExpectedRevision *int64
	DisplayName      *string
	Prompt           *string
	UseCase          *string
	Kind             *domain.SessionKind
	Harness          *domain.AgentHarness
	Model            *string
	Mode             *string
	Effort           *string
	RRule            *string
	Cron             *string
	Timezone         *string
	Enabled          *bool
}

// Create validates, canonicalizes, and persists an automation definition.
func (s *Service) Create(ctx context.Context, input CreateInput) (domain.Automation, error) {
	if s.store == nil {
		return domain.Automation{}, apierr.Internal("AUTOMATION_CREATE_FAILED", "Failed to create automation")
	}
	var req domain.AutomationRequest
	if domain.RestrictedAutomation(input.Target) {
		var saved domain.Automation
		var replay bool
		var err error
		req, saved, replay, err = s.request(ctx, input.RequestID, "", input)
		if err != nil || replay {
			return saved, err
		}
	} else if input.DraftGrant != nil || input.ContinueConversation || input.CompactAfterSuccess || input.CheckpointName != "" || input.Target != "" && input.Target != domain.AutomationProject || input.ApprovalMode != "" || input.UseMemories || input.MemoryScope != "" || input.AccountID != "" || input.RequestID != "" {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_TARGET", "Use target standalone or worktree for scheduled Chat agents", nil)
	}
	if input.TemplateID == "" {
		input.TemplateID = domain.AutomationTemplateCustom
	}
	if input.UseCase == "" {
		input.UseCase = domain.AutomationUseCaseUnknown
	}
	if !domain.ValidAutomationTemplateID(input.TemplateID) {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_TEMPLATE", "Unknown automation template", nil)
	}
	if !domain.ValidAutomationUseCase(input.UseCase) {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_USE_CASE", "Unknown automation use case", nil)
	}
	if input.Target != domain.AutomationStandalone {
		project, ok, err := s.store.GetProject(ctx, string(input.ProjectID))
		if err != nil {
			return domain.Automation{}, apierr.Internal("AUTOMATION_CREATE_FAILED", "Failed to create automation")
		}
		if !ok || !project.ArchivedAt.IsZero() {
			return domain.Automation{}, apierr.NotFound("PROJECT_NOT_FOUND", "Unknown project")
		}
	}
	displayName := strings.TrimSpace(input.DisplayName)
	if displayName == "" || utf8.RuneCountInString(displayName) > maxDisplayNameRunes {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_NAME", "Automation name must be between 1 and 120 characters", nil)
	}
	prompt := strings.TrimSpace(input.Prompt)
	if prompt == "" || len(prompt) > maxPromptBytes {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_PROMPT", "Automation prompt must be between 1 and 4096 bytes", nil)
	}
	if input.Kind != domain.KindWorker && input.Kind != domain.KindOrchestrator {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_KIND", "Automation kind must be worker or orchestrator", nil)
	}
	if input.Harness != "" && !input.Harness.IsKnown() {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_HARNESS", "Unknown automation harness", nil)
	}
	now := s.clock().UTC()
	trigger, err := s.validateTrigger(ctx, input.Trigger, input.Target, input.RRule != "" || input.Cron != "" || input.Timezone != "")
	if err != nil {
		return domain.Automation{}, err
	}
	var schedule Schedule
	if trigger == nil {
		schedule, err = CanonicalizeSchedule(ScheduleInput{RRule: input.RRule, Cron: input.Cron, Timezone: input.Timezone}, now)
		if err != nil {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_SCHEDULE", err.Error(), nil)
		}
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	rec := domain.Automation{
		DraftGrant: input.DraftGrant, Trigger: trigger,
		ContinueConversation: input.ContinueConversation, CompactAfterSuccess: input.CompactAfterSuccess, CheckpointName: input.CheckpointName, Target: input.Target, AccountID: input.AccountID, ApprovalMode: input.ApprovalMode, UseMemories: input.UseMemories, MemoryScope: input.MemoryScope,
		ID:          domain.AutomationID("automation-" + s.newID()),
		ProjectID:   input.ProjectID,
		DisplayName: displayName,
		Prompt:      prompt,
		TemplateID:  input.TemplateID,
		UseCase:     input.UseCase,
		Kind:        input.Kind,
		Harness:     input.Harness,
		Model:       strings.TrimSpace(input.Model),
		Mode:        strings.TrimSpace(input.Mode),
		Effort:      strings.TrimSpace(input.Effort),
		RRuleText:   schedule.RRuleText,
		Timezone:    schedule.Timezone,
		Enabled:     enabled,
		NextRunAt:   schedule.NextRunAt,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if domain.RestrictedAutomation(rec.Target) {
		if err := s.validateRestricted(ctx, rec); err != nil {
			return domain.Automation{}, err
		}
		return s.save(ctx, req, rec, nil, false)
	}
	created, err := s.store.CreateAutomation(ctx, rec)
	if err != nil {
		return domain.Automation{}, apierr.Internal("AUTOMATION_CREATE_FAILED", "Failed to create automation")
	}
	return created, nil
}

// Get returns one automation definition.
func (s *Service) Get(ctx context.Context, id domain.AutomationID) (domain.Automation, error) {
	rec, err := s.readDefinition(ctx, id)
	if err != nil {
		return domain.Automation{}, err
	}
	if _, err := s.checkpointContent(ctx, id, rec.CheckpointHead); err != nil {
		return domain.Automation{}, err
	}
	return s.withLatestRun(ctx, rec)
}

func (s *Service) readDefinition(ctx context.Context, id domain.AutomationID) (domain.Automation, error) {
	rec, ok, err := s.store.GetAutomation(ctx, id)
	if err != nil {
		return domain.Automation{}, apierr.Internal("AUTOMATION_READ_FAILED", "Failed to read automation")
	}
	if !ok {
		return domain.Automation{}, apierr.NotFound("AUTOMATION_NOT_FOUND", "Unknown automation")
	}
	return rec, nil
}

func (s *Service) withLatestRun(ctx context.Context, rec domain.Automation) (domain.Automation, error) {
	id := rec.ID
	latest, err := s.store.ListLatestAutomationRuns(ctx, []domain.AutomationID{id})
	if err != nil {
		return domain.Automation{}, apierr.Internal("AUTOMATION_READ_FAILED", "Failed to read automation")
	}
	if run, found := latest[id]; found {
		rec.LatestRun = &run
	}
	return rec, nil
}

// List returns a normalized page of definitions.
func (s *Service) List(ctx context.Context, filter domain.AutomationFilter) (domain.AutomationPage, error) {
	if filter.Limit == 0 {
		filter.Limit = 50
	}
	if filter.Limit < 0 || filter.Limit > 100 || filter.Offset < 0 {
		return domain.AutomationPage{}, apierr.Invalid("INVALID_PAGINATION", "Limit must be between 1 and 100 and offset cannot be negative", nil)
	}
	page, err := s.store.ListAutomations(ctx, filter)
	if err != nil {
		return domain.AutomationPage{}, apierr.Internal("AUTOMATION_LIST_FAILED", "Failed to list automations")
	}
	ids := make([]domain.AutomationID, 0, len(page.Items))
	for _, item := range page.Items {
		if _, err := s.checkpointContent(ctx, item.ID, item.CheckpointHead); err != nil {
			return domain.AutomationPage{}, err
		}
		ids = append(ids, item.ID)
	}
	latest, err := s.store.ListLatestAutomationRuns(ctx, ids)
	if err != nil {
		return domain.AutomationPage{}, apierr.Internal("AUTOMATION_LIST_FAILED", "Failed to list automations")
	}
	for i := range page.Items {
		if run, ok := latest[page.Items[i].ID]; ok {
			latestRun := run
			page.Items[i].LatestRun = &latestRun
		}
	}
	return page, nil
}

// Update validates a partial definition update and recomputes the next future
// occurrence when a schedule changes or a disabled definition is re-enabled.
func (s *Service) Update(ctx context.Context, id domain.AutomationID, input UpdateInput) (domain.Automation, error) {
	rec, err := s.readDefinition(ctx, id)
	if err != nil {
		return domain.Automation{}, err
	}
	var req domain.AutomationRequest
	if !domain.RestrictedAutomation(rec.Target) && (input.DraftGrant != nil || input.RevokeDraftGrant || input.ContinueConversation != nil || input.CompactAfterSuccess != nil || input.CheckpointName != nil || input.ConfirmCheckpointGeneration != nil || input.AccountID != nil || input.ApprovalMode != nil || input.MemoryScope != nil || input.UseMemories != nil) {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_TARGET", "Project automations do not support standalone settings", nil)
	}
	if domain.RestrictedAutomation(rec.Target) || input.RequestID != "" {
		if input.ExpectedRevision == nil {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_REVISION", "Guarded edits require expectedRevision", nil)
		}
		var saved domain.Automation
		var replay bool
		req, saved, replay, err = s.request(ctx, input.RequestID, id, input)
		if err != nil || replay {
			return saved, err
		}
	}
	if rec.ArchivedAt != nil {
		return domain.Automation{}, archivedConflict()
	}
	if input.ExpectedRevision != nil && *input.ExpectedRevision < 1 {
		return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_REVISION", "Expected revision must be positive", nil)
	}
	if input.ExpectedRevision != nil && *input.ExpectedRevision != rec.Revision {
		return domain.Automation{}, revisionConflict(rec.Revision)
	}
	original := rec
	if err := applyDraftGrant(&rec, input.DraftGrant, input.RevokeDraftGrant); err != nil {
		return domain.Automation{}, err
	}
	applyConversationPolicy(&rec, input.ContinueConversation, input.CompactAfterSuccess)
	if input.CheckpointName != nil {
		rec.CheckpointName = *input.CheckpointName
	}
	if input.Target != nil || input.ProjectID != nil {
		if !domain.RestrictedAutomation(rec.Target) || input.Target == nil ||
			!(*input.Target == domain.AutomationStandalone && input.ProjectID == nil ||
				*input.Target == domain.AutomationWorktree && input.ProjectID != nil && *input.ProjectID != "") {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_TARGET", "Choose No repository or a registered project", nil)
		}
		rec.Target, rec.ProjectID = *input.Target, ""
		if input.ProjectID != nil {
			rec.ProjectID = domain.ProjectID(*input.ProjectID)
		}
	}
	if input.ApprovalMode != nil {
		rec.ApprovalMode = *input.ApprovalMode
	}
	if input.UseMemories != nil {
		rec.UseMemories = *input.UseMemories
		if !rec.UseMemories {
			rec.MemoryScope = ""
		}
	}
	if input.MemoryScope != nil {
		rec.MemoryScope = *input.MemoryScope
	}
	if input.AccountID != nil {
		rec.AccountID = *input.AccountID
	}
	if input.UseCase != nil {
		if !domain.ValidAutomationUseCase(*input.UseCase) {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_USE_CASE", "Unknown automation use case", nil)
		}
		rec.UseCase = *input.UseCase
	}
	if input.DisplayName != nil {
		rec.DisplayName = strings.TrimSpace(*input.DisplayName)
		if rec.DisplayName == "" || utf8.RuneCountInString(rec.DisplayName) > maxDisplayNameRunes {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_NAME", "Automation name must be between 1 and 120 characters", nil)
		}
	}
	if input.Prompt != nil {
		rec.Prompt = strings.TrimSpace(*input.Prompt)
		if rec.Prompt == "" || len(rec.Prompt) > maxPromptBytes {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_PROMPT", "Automation prompt must be between 1 and 4096 bytes", nil)
		}
	}
	if input.Kind != nil {
		if *input.Kind != domain.KindWorker && (*input.Kind != domain.KindOrchestrator || domain.RestrictedAutomation(rec.Target)) {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_KIND", "Automation kind must be worker or orchestrator", nil)
		}
		rec.Kind = *input.Kind
	}
	if input.Harness != nil {
		if *input.Harness != "" && !input.Harness.IsKnown() {
			return domain.Automation{}, apierr.Invalid("INVALID_AUTOMATION_HARNESS", "Unknown automation harness", nil)
		}
		if rec.Harness != *input.Harness {
			// Model capabilities belong to the harness; explicit replacements below survive.
			rec.Model, rec.Mode, rec.Effort = "", "", ""
			if input.ApprovalMode == nil {
				rec.ApprovalMode = ""
			}
		}
		rec.Harness = *input.Harness
	}
	if input.Model != nil {
		rec.Model = strings.TrimSpace(*input.Model)
	}
	if input.Mode != nil {
		rec.Mode = strings.TrimSpace(*input.Mode)
	}
	if input.Effort != nil {
		rec.Effort = strings.TrimSpace(*input.Effort)
	}
	now := s.clock().UTC()
	if input.Enabled != nil {
		rec.Enabled = *input.Enabled
	}
	var expectedNext *time.Time
	resume := rec.Enabled && !original.Enabled
	timerFields := input.RRule != nil || input.Cron != nil || input.Timezone != nil
	if input.Trigger != nil || rec.Trigger != nil && (timerFields || resume) {
		t := input.Trigger
		if t == nil {
			t = rec.Trigger
		}
		rec.Trigger, err = s.validateTrigger(ctx, t, rec.Target, timerFields)
		if err != nil {
			return domain.Automation{}, err
		}
		if reflect.DeepEqual(original.Trigger, rec.Trigger) {
			rec.Trigger = original.Trigger
		}
		if rec.Trigger != nil && original.Trigger == nil {
			rec.RRuleText, rec.Timezone, rec.NextRunAt = "", "", time.Time{}
			expectedNext = &original.NextRunAt
		}
	}
	if rec.Trigger == nil && (timerFields || resume || original.Trigger != nil) {
		schedule, err := scheduleForEdit(original, input.RRule, input.Cron, input.Timezone, now)
		if err != nil {
			return domain.Automation{}, err
		}
		if resume || schedule.RRuleText != original.RRuleText || schedule.Timezone != original.Timezone {
			rec.RRuleText, rec.Timezone, rec.NextRunAt = schedule.RRuleText, schedule.Timezone, schedule.NextRunAt
			expectedNext = &original.NextRunAt
		}
	}
	if domain.RestrictedAutomation(rec.Target) {
		if checkpointWorkspaceChanged(original, rec) {
			rec.CheckpointHead = nil
		}
		if err := compatibleConversation(original, rec); err != nil {
			return domain.Automation{}, err
		}
		if checkpointChange(original, rec) {
			if input.ConfirmCheckpointGeneration == nil || *input.ConfirmCheckpointGeneration != rec.CheckpointGeneration {
				return domain.Automation{}, checkpointConflict()
			}
			rec.FenceCheckpoint = true
		}
		if checkpointWorkspaceChanged(original, rec) && input.DraftGrant == nil {
			rec.DraftGrant = nil
		}
		// Pausing and revoking must remain possible after credential loss.
		if input.RevokeDraftGrant {
			withoutGrant := original
			withoutGrant.DraftGrant = nil
			if rec == withoutGrant {
				rec.UpdatedAt = now
				return s.save(ctx, req, rec, nil, original.DraftGrant == nil)
			}
		}
		pauseOnly := input.Enabled != nil && !*input.Enabled
		withoutPause := rec
		withoutPause.Enabled = original.Enabled
		if !pauseOnly || withoutPause != original {
			if err := s.validateRestricted(ctx, rec); err != nil {
				return domain.Automation{}, err
			}
		}
		clearUnrenewedPending(&rec, original, input.DraftGrant)
	}
	if req.ID != "" {
		unchanged := rec == original
		rec.UpdatedAt = now
		return s.save(ctx, req, rec, expectedNext, unchanged)
	}
	if rec == original {
		return s.withLatestRun(ctx, original)
	}
	rec.UpdatedAt = now
	saved, ok, err := s.store.UpdateAutomation(ctx, rec, expectedNext)
	if errors.Is(err, domain.ErrAutomationHeld) {
		return domain.Automation{}, requestError(err)
	}
	if err != nil {
		return domain.Automation{}, apierr.Internal("AUTOMATION_UPDATE_FAILED", "Failed to update automation")
	}
	if !ok {
		current, err := s.readDefinition(ctx, id)
		if err != nil {
			return domain.Automation{}, err
		}
		if current.Revision == original.Revision {
			return domain.Automation{}, apierr.Conflict("AUTOMATION_SCHEDULE_ADVANCED", "Schedule advanced during edit. Refresh and retry.", nil)
		}
		return domain.Automation{}, revisionConflict(current.Revision)
	}
	return s.withLatestRun(ctx, saved)
}

func revisionConflict(current int64) error {
	return apierr.Conflict("AUTOMATION_REVISION_CONFLICT", "Automation changed. Reload before saving.", map[string]any{"currentRevision": current})
}

// Versions returns a page ordered by descending configuration revision.
func (s *Service) Versions(ctx context.Context, id domain.AutomationID, before, limit int64) (domain.AutomationVersionPage, error) {
	if before < 0 || limit < 1 || limit > 100 {
		return domain.AutomationVersionPage{}, apierr.Invalid("INVALID_PAGINATION", "Invalid version page", nil)
	}
	if _, err := s.readDefinition(ctx, id); err != nil {
		return domain.AutomationVersionPage{}, err
	}
	page, err := s.store.ListAutomationVersions(ctx, id, before, limit)
	if err != nil {
		return domain.AutomationVersionPage{}, apierr.Internal("AUTOMATION_VERSION_LIST_FAILED", "Failed to list automation versions")
	}
	return page, nil
}

// PreviewInput can describe a new schedule or a partial edit to an existing one.
type PreviewInput struct {
	DraftGrant           *domain.AutomationDraftGrant `json:",omitempty"`
	RevokeDraftGrant     bool                         `json:",omitempty"`
	ContinueConversation *bool                        `json:",omitempty"`
	CompactAfterSuccess  *bool                        `json:",omitempty"`
	CheckpointName       *string

	ApprovalMode             *domain.PermissionMode
	UseMemories              *bool
	MemoryScope              *string
	ProjectID                domain.ProjectID
	Target                   string
	AccountID, Model, Effort *string
	Harness                  *domain.AgentHarness
	AutomationID             domain.AutomationID
	RRule, Cron, Timezone    *string
	Count                    *int
}

// PreviewResult includes the policy for the resolved worker, including
// partial edits that inherit the target from an existing definition.
type PreviewResult struct {
	Schedule
	WorkerInstructions    string
	DraftOnlyInstructions string
	Repositories          []domain.AutomationRepository
}

// Preview is read-only. It uses the same clock, edit semantics and recurrence
// calculation as a save, without allocating an occurrence or advancing a cursor.
func (s *Service) Preview(ctx context.Context, input PreviewInput) (PreviewResult, error) {
	count := 5
	if input.Count != nil {
		count = *input.Count
	}
	if count < 1 || count > MaxPreviewCount {
		return PreviewResult{}, apierr.Invalid("INVALID_PREVIEW_COUNT", "Invalid number of occurrences", nil)
	}
	var rec domain.Automation
	if input.AutomationID != "" {
		var err error
		rec, err = s.readDefinition(ctx, input.AutomationID)
		if err != nil {
			return PreviewResult{}, err
		}
	}
	original := rec
	var result PreviewResult
	if domain.RestrictedAutomation(input.Target) || domain.RestrictedAutomation(rec.Target) {
		applyConversationPolicy(&rec, input.ContinueConversation, input.CompactAfterSuccess)
		if input.CheckpointName != nil {
			rec.CheckpointName = *input.CheckpointName
		}
		result.WorkerInstructions = WorkerInstructions + checkpointInstructions(rec.CheckpointName)
		if rec.ContinueConversation {
			result.WorkerInstructions += "\nContinue from the last successful turn. Provider context limits apply. Missing or incompatible history blocks launch. Reset or turn off continuation to run fresh."
			if rec.CompactAfterSuccess {
				result.WorkerInstructions += " After successful work, AO waits for verified compaction before saving the checkpoint. Earlier details may be lost."
			}
		}
		switching := domain.RestrictedAutomation(rec.Target) && domain.RestrictedAutomation(input.Target) &&
			(input.Target != rec.Target || input.ProjectID != "")
		if input.AutomationID == "" || switching {
			rec.Target, rec.ProjectID = input.Target, input.ProjectID
		} else if input.Target != "" && input.Target != rec.Target || input.ProjectID != "" && input.ProjectID != rec.ProjectID {
			return PreviewResult{}, apierr.Invalid("INVALID_AUTOMATION_TARGET", "Cannot change the automation target", nil)
		}
		if checkpointWorkspaceChanged(original, rec) {
			rec.DraftGrant = nil
		}
		if err := applyDraftGrant(&rec, input.DraftGrant, input.RevokeDraftGrant); err != nil {
			return PreviewResult{}, err
		}
		if err := s.validateDraftGrant(ctx, rec); err != nil {
			return PreviewResult{}, err
		}
		rec.Kind = domain.KindWorker
		if input.Harness != nil && *input.Harness != rec.Harness {
			rec.Harness = *input.Harness
			rec.Model, rec.Effort = "", ""
			rec.ApprovalMode = ""
		}
		if input.ApprovalMode != nil {
			rec.ApprovalMode = *input.ApprovalMode
		}
		if input.UseMemories != nil {
			rec.UseMemories = *input.UseMemories
			if !rec.UseMemories {
				rec.MemoryScope = ""
			}
		}
		if input.MemoryScope != nil {
			rec.MemoryScope = *input.MemoryScope
		}
		if input.AccountID != nil {
			rec.AccountID = *input.AccountID
		}
		if input.Model != nil {
			rec.Model = strings.TrimSpace(*input.Model)
		}
		if input.Effort != nil {
			rec.Effort = strings.TrimSpace(*input.Effort)
		}
		if checkpointWorkspaceChanged(original, rec) {
			if rec.CheckpointHead != nil {
				result.WorkerInstructions += "\nChanging workspace clears the retained conversation and file. The first run in this workspace starts empty."
			}
			rec.CheckpointHead = nil
		}
		if rec.ContinueConversation && rec.CheckpointHead != nil {
			if err := s.checkConversation(ctx, rec.ID, rec.CheckpointHead); err != nil {
				return PreviewResult{}, err
			}
			if rec.CheckpointHead.Status == "missing" {
				return PreviewResult{}, apierr.Conflict("CHECKPOINT_MISSING", "Retained state is unavailable. Reset the checkpoint or turn off continuation to keep only a valid file.", nil)
			}
		}
		if err := compatibleConversation(original, rec); err != nil {
			return PreviewResult{}, err
		}
		if err := s.validateAgent(ctx, rec); err != nil {
			return PreviewResult{}, err
		}
	} else if input.DraftGrant != nil || input.RevokeDraftGrant || input.ContinueConversation != nil || input.CompactAfterSuccess != nil || input.CheckpointName != nil || input.ProjectID != "" || input.Target != "" && input.Target != domain.AutomationProject || input.ApprovalMode != nil || input.UseMemories != nil || input.MemoryScope != nil || input.AccountID != nil || input.Harness != nil || input.Model != nil || input.Effort != nil {
		return PreviewResult{}, apierr.Invalid("INVALID_AUTOMATION_TARGET", "Use target standalone or worktree to preview a scheduled agent", nil)
	}
	schedule, err := scheduleForEdit(rec, input.RRule, input.Cron, input.Timezone, s.clock().UTC())
	if err != nil {
		return PreviewResult{}, err
	}
	if domain.RestrictedAutomation(rec.Target) {
		rec.RRuleText, rec.Timezone = schedule.RRuleText, schedule.Timezone
		clearUnrenewedPending(&rec, original, input.DraftGrant)
		// The timer preview does not see every edit (for example, a prompt
		// change) or the event carried by a retry. Supply the restricted
		// brief too so clients never have to rewrite worker instructions.
		if g := rec.DraftGrant; g != nil && g.MarkPending {
			drafts := *g
			drafts.MarkPending = false
			result.DraftOnlyInstructions = result.WorkerInstructions + draftInstructions(&drafts)
		}
		result.WorkerInstructions += draftInstructions(rec.DraftGrant)
	}
	if rec.Target == domain.AutomationWorktree {
		result.Repositories, err = s.previewWorktree(ctx, rec.ProjectID)
		if err != nil {
			return PreviewResult{}, err
		}
	}
	schedule.NextRuns = schedule.NextRuns[:min(count, len(schedule.NextRuns))]
	result.Schedule = schedule
	return result, nil
}

func scheduleForEdit(rec domain.Automation, rule, cron, zone *string, now time.Time) (Schedule, error) {
	input := ScheduleInput{Timezone: rec.Timezone}
	if zone != nil {
		input.Timezone = *zone
	}
	if rule != nil {
		input.RRule = *rule
	}
	if cron != nil {
		input.Cron = *cron
	}
	if rule == nil && cron == nil {
		input.RRule, input.AnchorTimezone = rec.RRuleText, rec.Timezone
	} else if strings.TrimSpace(input.Timezone) == rec.Timezone {
		input.PreviousRule = rec.RRuleText
	}
	schedule, err := CanonicalizeSchedule(input, now)
	if err != nil {
		return Schedule{}, apierr.Invalid("INVALID_AUTOMATION_SCHEDULE", err.Error(), nil)
	}
	return schedule, nil
}

// Delete removes a definition and its run history. Linked sessions survive by
// the database foreign-key contract.
func (s *Service) Delete(ctx context.Context, id domain.AutomationID) error {
	rec, err := s.readDefinition(ctx, id)
	if err != nil {
		return err
	}
	if domain.RestrictedAutomation(rec.Target) {
		return apierr.Conflict("AUTOMATION_PAUSE_REQUIRED", "Pause restricted automations with a guarded edit to preserve their run history", nil)
	}
	ok, err := s.store.DeleteAutomation(ctx, id)
	if err != nil {
		return apierr.Internal("AUTOMATION_DELETE_FAILED", "Failed to delete automation")
	}
	if !ok {
		return apierr.NotFound("AUTOMATION_NOT_FOUND", "Unknown automation")
	}
	return nil
}

// Runs returns one definition's newest-first durable run history.
func (s *Service) Runs(ctx context.Context, filter domain.AutomationRunFilter) (domain.AutomationRunPage, error) {
	if _, err := s.Get(ctx, filter.AutomationID); err != nil {
		return domain.AutomationRunPage{}, err
	}
	if filter.Limit == 0 {
		filter.Limit = 50
	}
	if filter.Limit < 0 || filter.Limit > 100 || filter.Offset < 0 {
		return domain.AutomationRunPage{}, apierr.Invalid("INVALID_PAGINATION", "Limit must be between 1 and 100 and offset cannot be negative", nil)
	}
	page, err := s.store.ListAutomationRuns(ctx, filter)
	if err != nil {
		return domain.AutomationRunPage{}, apierr.Internal("AUTOMATION_RUN_LIST_FAILED", "Failed to list automation runs")
	}
	return page, nil
}

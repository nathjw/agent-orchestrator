// Package workqueue owns project queue intent and durable scheduling.
package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Store is the queue's transactional persistence boundary.
type Store interface {
	humanContinuationStore
	GetWorkQueueStateNotice(context.Context, domain.ProjectID) (domain.WorkQueueStateNotice, bool, error)
	PrepareWorkQueueStateNotice(context.Context, domain.WorkQueueStateNotice) error
	PublishWorkQueueStateNotice(context.Context, domain.ProjectID, string) error
	ListSessions(context.Context, domain.ProjectID) ([]domain.SessionRecord, error)
	SetCoordinationWakeState(context.Context, string, string, string, time.Time) error
	FinishCoordinationWork(context.Context, string, string, string, string, time.Time) error
	ListFailedWorkQueueInputs(context.Context, string) ([]domain.CoordinationWork, error)
	UncertainWorkQueueInput(context.Context, string) (string, error)
	GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error)
	AdvanceWorkQueueEpoch(context.Context, domain.ProjectID, time.Time) (domain.ProjectWorkQueue, error)
	GetProject(context.Context, string) (domain.ProjectRecord, bool, error)
	EnsureWorkQueue(context.Context, domain.ProjectID, string, time.Time) error
	GetWorkQueue(context.Context, domain.ProjectID) (domain.ProjectWorkQueue, bool, error)
	ListScheduledWorkQueues(context.Context, ...domain.ProjectID) ([]domain.ProjectWorkQueue, error)
	SetWorkQueueRunning(context.Context, domain.ProjectID, int64, bool, string, time.Time) (domain.ProjectWorkQueue, error)
	SetWorkQueueError(context.Context, domain.ProjectID, string, time.Time) error
	ListWorkQueueLanes(context.Context, domain.ProjectID) ([]domain.WorkQueueLane, error)
	CreateWorkQueueLane(context.Context, domain.WorkQueueLane) (domain.WorkQueueLane, error)
	UpdateWorkQueueLane(context.Context, domain.WorkQueueLane, domain.WorkQueueLaneSettings) error
	RenameWorkQueueLane(context.Context, domain.ProjectID, string, string) error
	SetWorkQueueLanePaused(context.Context, domain.ProjectID, string, bool) error
	SetWorkQueueLaneConcurrency(context.Context, domain.ProjectID, string, int) error
	DeleteWorkQueueLane(context.Context, domain.ProjectID, string) error
	CreateWorkQueueItem(context.Context, domain.WorkQueueItem) (domain.WorkQueueItem, error)
	GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error)
	WorkQueueSupervisor(context.Context, string) (domain.SessionID, error)
	WorkQueueItemForSession(context.Context, domain.SessionID) (domain.WorkQueueItem, bool, error)
	ListWorkQueueItems(context.Context, domain.ProjectID) ([]domain.WorkQueueItem, error)
	ListWorkQueueFollowupOwners(context.Context, domain.ProjectID) ([]domain.WorkQueueItem, error)
	GetWorkQueuePause(context.Context, string) (domain.WorkQueuePause, bool, error)
	CompleteWorkQueueFollowupCancellation(context.Context, domain.WorkQueueItem, int64, time.Time) error
	InvalidateWorkQueueFollowupCancellation(context.Context, domain.WorkQueueItem, int64) (bool, error)
	CancelCompletedWorkQueueFollowup(context.Context, domain.WorkQueueItem, time.Time) error
	SetWorkQueueFollowupError(context.Context, domain.WorkQueueItem, string, time.Time) (bool, error)
	ListActiveWorkQueueItems(context.Context, domain.ProjectID) ([]domain.WorkQueueItem, error)
	ListActiveAndFailedWorkQueueItems(context.Context, domain.ProjectID) ([]domain.WorkQueueItem, error)
	EditWorkQueueDraft(context.Context, *domain.WorkQueueItem, domain.SessionID) error
	TransitionWorkQueueDraft(context.Context, *domain.WorkQueueItem, domain.SessionID) error
	DeleteWorkQueueDraft(context.Context, domain.ProjectID, string, int64, domain.SessionID, time.Time) error
	EditWorkQueueItem(context.Context, domain.WorkQueueItem) error
	CheckWorkflowStart(context.Context, domain.WorkQueueItem) error
	DeleteWorkQueueItem(context.Context, domain.ProjectID, string, int64) error
	MoveWorkQueueItem(context.Context, domain.ProjectID, string, string, string, string, int64, time.Time) error
	ClaimWorkQueueItem(context.Context, domain.ProjectID, string, string, time.Time) (domain.WorkQueueItem, bool, error)
	UpdateWorkQueueItem(context.Context, domain.WorkQueueItem) error
	ReopenWorkQueueItemForPR(context.Context, domain.WorkQueueItem, int64, time.Time) (bool, error)
}

// Deps injects host role defaults and the ordinary session execution boundary.
type Deps struct {
	HostID        string
	Attachments   *attachmentstore.Store
	Store         Store
	Defaults      func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error)
	Now           func() time.Time
	NewID         func() string
	Runtime       Runtime
	Notifications interface {
		Notify(context.Context, ports.NotificationIntent) error
	}
}

// Service keeps UI requests independent from the scheduler's lifetime.
type Service struct {
	DispatchGate    *dispatch.Gate
	d               Deps
	wake            chan struct{}
	wakeMu          sync.Mutex
	wakeAll         bool
	wakeProjects    map[domain.ProjectID]struct{}
	noticeLocks     sync.Map
	attachmentLocks [64]sync.Mutex
}

// New constructs the queue service without starting any agent.
func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.NewID == nil {
		d.NewID = uuid.NewString
	}
	return &Service{d: d, wake: make(chan struct{}, 1)}
}

// Wake requests a global sweep for changes without a known project.
func (s *Service) Wake() { s.WakeProject("") }

// WakeProject coalesces changes while preserving every affected project. An
// unscoped wake supersedes any narrower work already waiting for admission.
func (s *Service) WakeProject(project domain.ProjectID) {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	if s.wakeAll {
		return
	}
	waiting := len(s.wakeProjects) != 0
	if project == "" {
		s.wakeAll = true
		clear(s.wakeProjects)
	} else {
		if s.wakeProjects == nil {
			s.wakeProjects = make(map[domain.ProjectID]struct{})
		}
		s.wakeProjects[project] = struct{}{}
	}
	if !waiting {
		s.wake <- struct{}{}
	}
}

func (s *Service) takeWakeProjects() []domain.ProjectID {
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()
	projects := slices.Collect(maps.Keys(s.wakeProjects))
	s.wakeAll = false
	clear(s.wakeProjects)
	return projects
}

// ItemInput is an immutable create intent or a revision-fenced pending edit.
type ItemInput struct {
	WorkflowReaderKey string `json:"workflowReaderKey,omitempty" description:"Require the workflow reader settings shown in the preview when saving executable work."`

	TaskGroup       *domain.TaskGroupRef      `json:"taskGroup,omitempty"`
	DependencyIDs   []string                  `json:"dependencyIds,omitempty" maxItems:"1000"`
	ClientRequestID string                    `json:"clientRequestId,omitempty" maxLength:"64"`
	LaneID          string                    `json:"laneId"`
	Title           string                    `json:"title,omitempty" maxLength:"120"`
	Parallelisable  *bool                     `json:"parallelisable,omitempty"`
	Category        *string                   `json:"category,omitempty" enum:"feature,bug,chore,other"`
	Draft           *bool                     `json:"draft,omitempty"`
	Prompt          string                    `json:"prompt" maxLength:"102400"`
	Settings        *domain.WorkQueueSettings `json:"settings,omitempty"`
	Attachments     *[]AttachmentInput        `json:"attachments,omitempty" maxItems:"8"`
	Revision        int64                     `json:"revision,omitempty"`
}

func (s *Service) checkProject(ctx context.Context, id domain.ProjectID, write bool) (domain.ProjectRecord, error) {
	if caller.HasAutomationScope(ctx) {
		return domain.ProjectRecord{}, apierr.Forbidden("AUTOMATION_INVOCATION_RESTRICTED", "Scheduled sessions cannot access general queue operations")
	}
	p, ok, err := s.d.Store.GetProject(ctx, string(id))
	if err != nil {
		return p, err
	}
	if !ok {
		return p, apierr.NotFound("PROJECT_NOT_FOUND", "Project not found")
	}
	if write && !p.ArchivedAt.IsZero() {
		return p, changed(domain.ErrWorkQueueProjectArchived)
	}
	return p, nil
}

func (s *Service) project(ctx context.Context, id domain.ProjectID, write bool) (domain.ProjectRecord, error) {
	p, err := s.checkProject(ctx, id, write)
	if err != nil {
		return p, err
	}
	if err := s.d.Store.EnsureWorkQueue(ctx, id, s.d.NewID(), s.d.Now().UTC()); err != nil {
		return p, err
	}
	return p, nil
}
func (s *Service) defaults(ctx context.Context, p domain.ProjectRecord) (domain.WorkQueueSettings, error) {
	var out domain.WorkQueueSettings
	var err error
	if p.Config.WorkQueueDefaults != nil {
		out = *p.Config.WorkQueueDefaults
	} else {
		out, err = s.d.Defaults(ctx, p)
	}
	out.WorkflowPanelKey = ""
	out.WorkflowPublisher = nil
	out.TaskType = out.TaskType.WithDefault()
	out.Mode = domain.NormalizeSessionMode(out.Mode)
	if out.TaskAgents == nil {
		out.TaskAgents = []domain.AgentPreset{}
	}
	return out, err
}

// Saved settings replace defaults as a unit. A proposal can override the
// inherited reference only when starting from project defaults. Resolve the
// workflow after this step, so clearing a saved choice stays an explicit Default.
func (s *Service) launchSettings(ctx context.Context, p domain.ProjectRecord, saved *domain.WorkQueueSettings, ref *string) (*domain.WorkQueueSettings, error) {
	if saved != nil {
		return saved, nil
	}
	settings, err := s.defaults(ctx, p)
	if err != nil {
		return nil, err
	}
	if ref != nil {
		settings.WorkflowRef = *ref
	}
	return &settings, nil
}

// View reads a bounded project queue screen and current launch defaults.
func (s *Service) View(ctx context.Context, id domain.ProjectID) (domain.WorkQueueView, error) {
	var out domain.WorkQueueView
	p, err := s.project(ctx, id, false)
	if err != nil {
		return out, err
	}
	out.Queue, _, err = s.d.Store.GetWorkQueue(ctx, id)
	if err != nil {
		return out, err
	}
	out.Lanes, err = s.d.Store.ListWorkQueueLanes(ctx, id)
	if err != nil {
		return out, err
	}
	rows, err := s.d.Store.ListWorkQueueItems(ctx, id)
	if err != nil {
		return out, err
	}
	out.HasMore = len(rows) > 1000
	if out.HasMore {
		rows = rows[:1000]
	}
	out.Items = make([]domain.WorkQueueItemSummary, 0, len(rows))
	followups, err := s.d.Store.ListWorkQueueFollowupOwners(ctx, id)
	if err != nil {
		return out, err
	}
	cancellable := make(map[string]bool, len(followups))
	for _, owner := range followups {
		cancellable[owner.ID] = true
	}
	for _, r := range rows {
		card := summary(r)
		card.CanCancelFollowup = cancellable[r.ID] && p.ArchivedAt.IsZero()
		card.FollowupFailed = r.Outcome == "completed" && r.FollowupFailureRevision > 0 &&
			strings.HasPrefix(r.Error, manualInterventionPrefix) && (!r.CancelRequested || cancellable[r.ID])
		out.Items = append(out.Items, card)
	}
	out.Defaults, err = s.defaults(ctx, p)
	return out, err
}
func summary(r domain.WorkQueueItem) domain.WorkQueueItemSummary {
	return domain.WorkQueueItemSummary{
		Dependencies: r.Dependencies, Dependents: r.Dependents, TaskGroupID: r.TaskGroupID, MaxCostUSD: r.Settings.MaxCostUSD,
		Reviewer: r.Settings.Reviewer, AdditionalReviewers: r.Settings.AdditionalReviewers,
		RaisedByAgent: r.RaisedByAgent, ID: r.ID, ProjectID: r.ProjectID, LaneID: r.LaneID, Position: r.Position, Title: r.Title, Parallelisable: r.Parallelisable, Category: r.Category, Draft: r.Draft, PromptPreview: domain.BoundCoordinationText(r.Prompt, 512), Lead: r.Settings.Lead,
		WorkflowRef: r.Settings.WorkflowRef, TaskType: r.Settings.TaskType.WithDefault(), TaskEligibility: r.Settings.TaskType.Eligibility(), TaskAgentCount: len(r.Settings.TaskAgents), AutoReview: r.Settings.AutoReview, AutoMerge: r.Settings.AutoMerge, Mode: r.Settings.Mode, State: r.State, Phase: r.Phase, Outcome: r.Outcome, Error: r.Error,
		LeadSessionID: r.LeadSessionID, CancelRequested: r.CancelRequested, Revision: r.Revision, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, StartedAt: r.StartedAt, CompletedAt: r.CompletedAt}
}

// Item reads one full saved prompt and its frozen settings.
func (s *Service) Item(ctx context.Context, project domain.ProjectID, id string) (domain.WorkQueueItem, error) {
	if caller.HasAutomationScope(ctx) {
		return domain.WorkQueueItem{}, apierr.Forbidden("AUTOMATION_INVOCATION_RESTRICTED", "Scheduled sessions cannot access general queue operations")
	}
	r, ok, err := s.d.Store.GetWorkQueueItem(ctx, id)
	if err != nil {
		return r, err
	}
	if !ok || (project != "" && r.ProjectID != project) {
		return r, apierr.NotFound("WORK_ITEM_NOT_FOUND", "Work item not found")
	}
	return r, nil
}
func (s *Service) lane(ctx context.Context, project domain.ProjectID, id string) error {
	rows, err := s.d.Store.ListWorkQueueLanes(ctx, project)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID == id {
			return nil
		}
	}
	return apierr.NotFound("WORK_LANE_NOT_FOUND", "Lane not found")
}

// Create saves one idempotent pending assignment.
func (s *Service) Create(ctx context.Context, project domain.ProjectID, in ItemInput) (out domain.WorkQueueItem, err error) {
	return s.create(ctx, project, in, nil, nil)
}

func (s *Service) create(ctx context.Context, project domain.ProjectID, in ItemInput, raisedBy *domain.WorkQueueAgent, workflowRef *string) (out domain.WorkQueueItem, err error) {
	p, err := s.project(ctx, project, true)
	if err != nil {
		return out, err
	}
	if !domain.ValidCoordinationRequestID(in.ClientRequestID) || len(in.ClientRequestID) > 64 {
		return out, invalid(fmt.Errorf("a safe client request ID of at most 64 characters is required"))
	}
	category := "other"
	if in.Category != nil {
		category = *in.Category
	}
	if err := domain.ValidateWorkQueueCategory(category); err != nil {
		return out, invalid(err)
	}
	// Treat explicit defaults and omitted fields as the same idempotent request.
	fingerprintInput := in
	if category == "other" {
		fingerprintInput.Category = nil
	}
	if in.Draft != nil && !*in.Draft {
		fingerprintInput.Draft = nil
	}
	if in.Parallelisable != nil && !*in.Parallelisable {
		fingerprintInput.Parallelisable = nil
	}
	var raisedBySession domain.SessionID
	if raisedBy != nil {
		raisedBySession = raisedBy.SessionID
	}
	data, _ := json.Marshal(struct {
		Project     domain.ProjectID
		Input       ItemInput
		RaisedBy    domain.SessionID `json:",omitempty"`
		WorkflowRef *string          `json:",omitempty"`
	}{project, fingerprintInput, raisedBySession, workflowRef})
	hash := sha256.Sum256(data)
	fingerprint := hex.EncodeToString(hash[:])
	id := "wq-" + in.ClientRequestID
	unlock := s.lockAttachmentOwner(id)
	defer unlock()
	if old, ok, err := s.d.Store.GetWorkQueueItem(ctx, id); err != nil {
		return out, err
	} else if ok {
		if old.CreationHash != fingerprint || old.ProjectID != project {
			return out, changed(domain.ErrWorkQueueConflict)
		}
		return old, s.pruneAttachments(ctx, project, id)
	}
	if strings.TrimSpace(in.Title) == "" {
		return out, invalid(fmt.Errorf("enter a work item title"))
	}
	if err := domain.ValidateWorkQueueTitle(in.Title); err != nil {
		return out, invalid(err)
	}

	// Resolve an omitted proposal lane after the retry lookup, keeping its original
	// request identity stable if a person later moves the item or removes a lane.
	if raisedBy != nil && in.LaneID == "" {
		lanes, err := s.d.Store.ListWorkQueueLanes(ctx, project)
		if err != nil {
			return out, err
		}
		if len(lanes) == 0 {
			return out, invalid(fmt.Errorf("choose a lane"))
		}
		in.LaneID = lanes[0].ID
	}
	if err := s.lane(ctx, project, in.LaneID); err != nil {
		return out, err
	}
	settings, err := s.launchSettings(ctx, p, in.Settings, workflowRef)
	if err != nil {
		return out, err
	}
	if err := settings.ValidatePrompt(in.Prompt, in.Draft != nil && *in.Draft && raisedBy == nil); err != nil {
		return out, invalid(err)
	}
	if err := s.validateReviewTarget(ctx, project, *settings); err != nil {
		return out, invalid(err)
	}
	if err := settings.Validate(); err != nil {
		return out, invalid(err)
	}
	defer func() { err = errors.Join(err, s.pruneAttachments(ctx, project, id)) }()
	attachments, err := s.saveAttachments(ctx, id, nil, in.Attachments)
	if err != nil {
		return out, err
	}
	out, err = s.d.Store.CreateWorkQueueItem(ctx, domain.WorkQueueItem{
		ID: id, ProjectID: project, LaneID: in.LaneID, TaskGroupChange: in.TaskGroup, DependencyIDs: in.DependencyIDs,
		RaisedByAgent: raisedBy, Attachments: attachments, Title: strings.TrimSpace(in.Title), Category: category,
		Parallelisable: in.Parallelisable != nil && *in.Parallelisable, Draft: in.Draft != nil && *in.Draft,
		Prompt: in.Prompt, Settings: *settings, WorkflowReaderKey: in.WorkflowReaderKey,
		CreationHash: fingerprint, CreatedAt: s.d.Now().UTC(),
	})
	s.WakeProject(project)
	return out, changed(err)
}

// Edit changes only revision-matched pending work.
func (s *Service) Edit(ctx context.Context, project domain.ProjectID, id string, in ItemInput) (out domain.WorkQueueItem, err error) {
	unlock := s.lockAttachmentOwner(id)
	defer unlock()
	if _, err := s.project(ctx, project, true); err != nil {
		return domain.WorkQueueItem{}, err
	}
	r, err := s.Item(ctx, project, id)
	if err != nil {
		return r, err
	}
	defer func() { err = errors.Join(err, s.pruneAttachments(ctx, project, id)) }()
	if r.State != "pending" || r.Revision != in.Revision {
		return r, changed(domain.ErrWorkQueueConflict)
	}
	if err := domain.ValidateWorkQueueTitle(in.Title); err != nil {
		return r, invalid(err)
	}

	if err := s.lane(ctx, project, in.LaneID); err != nil {
		return r, err
	}
	if in.Category != nil {
		if err := domain.ValidateWorkQueueCategory(*in.Category); err != nil {
			return r, invalid(err)
		}
		r.Category = *in.Category
	}
	if in.DependencyIDs != nil {
		r.DependencyIDs = in.DependencyIDs
	}
	r.TaskGroupChange = in.TaskGroup
	r.WorkflowReaderKey = in.WorkflowReaderKey
	r.Title = strings.TrimSpace(in.Title)
	if in.Draft != nil {
		r.Draft = *in.Draft
	}
	if in.Parallelisable != nil {
		r.Parallelisable = *in.Parallelisable
	}
	r.Prompt = in.Prompt
	r.LaneID = in.LaneID
	r.Revision = in.Revision
	r.UpdatedAt = s.d.Now().UTC()
	if in.Settings != nil {
		r.Settings = *in.Settings
	}
	if err := r.Settings.ValidatePrompt(r.Prompt, r.Draft); err != nil {
		return r, invalid(err)
	}
	if err := s.validateReviewTarget(ctx, project, r.Settings); err != nil {
		return r, invalid(err)
	}
	if err := r.Settings.Validate(); err != nil {
		return r, invalid(err)
	}
	r.Attachments, err = s.saveAttachments(ctx, id, r.Attachments, in.Attachments)
	if err != nil {
		return r, err
	}
	if err := s.d.Store.EditWorkQueueItem(ctx, r); err != nil {
		return r, changed(err)
	}
	s.WakeProject(project)
	return s.Item(ctx, project, id)
}

// Delete removes only a pending item.
func (s *Service) Delete(ctx context.Context, project domain.ProjectID, id string, revision int64) (err error) {
	unlock := s.lockAttachmentOwner(id)
	defer unlock()
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	defer s.WakeProject(project)
	defer func() { err = errors.Join(err, s.pruneAttachments(ctx, project, id)) }()
	return changed(s.d.Store.DeleteWorkQueueItem(ctx, project, id, revision))
}

// Move atomically reorders or moves pending work.
func (s *Service) Move(ctx context.Context, project domain.ProjectID, id, lane, before, after string, revision int64) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	defer s.WakeProject(project)
	return changed(s.d.Store.MoveWorkQueueItem(ctx, project, id, lane, before, after, revision, s.d.Now().UTC()))
}

// AddLane appends a bounded lane with the default concurrency.
func (s *Service) AddLane(ctx context.Context, project domain.ProjectID, name string) (domain.WorkQueueLane, error) {
	return s.AddLaneWithConcurrency(ctx, project, name, domain.DefaultWorkQueueLaneConcurrency)
}

// AddLaneWithConcurrency appends a lane and bounds how many items may overlap.
func (s *Service) AddLaneWithConcurrency(ctx context.Context, project domain.ProjectID, name string, maxConcurrency int) (domain.WorkQueueLane, error) {
	var out domain.WorkQueueLane
	if _, err := s.project(ctx, project, true); err != nil {
		return out, err
	}
	name = strings.TrimSpace(name)
	if err := domain.ValidateWorkQueueLaneName(name); err != nil {
		return out, invalid(err)
	}
	if err := domain.ValidateWorkQueueLaneConcurrency(maxConcurrency); err != nil {
		return out, invalid(err)
	}
	out, err := s.d.Store.CreateWorkQueueLane(ctx, domain.WorkQueueLane{ID: s.d.NewID(), ProjectID: project, Name: name, MaxConcurrency: maxConcurrency, CreatedAt: s.d.Now().UTC()})
	s.WakeProject(project)
	return out, changed(err)
}

// UpdateLane never initializes a missing queue or changes running jobs.
func (s *Service) UpdateLane(ctx context.Context, reviewed domain.WorkQueueLane, next domain.WorkQueueLaneSettings) error {
	if _, err := s.checkProject(ctx, reviewed.ProjectID, true); err != nil {
		return err
	}
	next.Name = strings.TrimSpace(next.Name)
	if err := next.Validate(); err != nil {
		return invalid(err)
	}
	err := s.d.Store.UpdateWorkQueueLane(ctx, reviewed, next)
	if errors.Is(err, domain.ErrWorkQueueConflict) {
		return apierr.Conflict("WORK_QUEUE_LANE_CHANGED", "The lane changed or was deleted. Review the latest queue.", nil)
	}
	if err != nil {
		return changed(err)
	}
	s.WakeProject(reviewed.ProjectID)
	return nil
}

// RenameLane changes a lane display name.
func (s *Service) RenameLane(ctx context.Context, project domain.ProjectID, id, name string) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if err := domain.ValidateWorkQueueLaneName(name); err != nil {
		return invalid(err)
	}
	return changed(s.d.Store.RenameWorkQueueLane(ctx, project, id, name))
}

// SetLanePaused holds new admissions without interrupting existing work.
func (s *Service) SetLanePaused(ctx context.Context, project domain.ProjectID, id string, paused bool) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	err := s.d.Store.SetWorkQueueLanePaused(ctx, project, id, paused)
	s.WakeProject(project)
	return changed(err)
}

// SetLaneConcurrency changes the lane's overlap limit and wakes pending work.
func (s *Service) SetLaneConcurrency(ctx context.Context, project domain.ProjectID, id string, maxConcurrency int) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	if err := domain.ValidateWorkQueueLaneConcurrency(maxConcurrency); err != nil {
		return invalid(err)
	}
	err := s.d.Store.SetWorkQueueLaneConcurrency(ctx, project, id, maxConcurrency)
	s.WakeProject(project)
	return changed(err)
}

// DeleteLane removes an empty lane while retaining the last lane.
func (s *Service) DeleteLane(ctx context.Context, project domain.ProjectID, id string) error {
	if _, err := s.project(ctx, project, true); err != nil {
		return err
	}
	return changed(s.d.Store.DeleteWorkQueueLane(ctx, project, id))
}
func invalid(err error) error { return apierr.Invalid("INVALID_WORK_QUEUE", err.Error(), nil) }
func changed(err error) error {
	if errors.Is(err, domain.ErrWorkQueueProjectArchived) {
		return apierr.Conflict("PROJECT_ARCHIVED", "Restore this project before changing its queue", nil)
	}
	if errors.Is(err, domain.ErrTaskGroupBudget) {
		return apierr.Conflict("TASK_GROUP_BUDGET", err.Error(), nil)
	}
	if errors.Is(err, domain.ErrTaskGroupConflict) {
		return apierr.Conflict("TASK_GROUP_CHANGED", domain.ErrTaskGroupConflict.Error(), nil)
	}
	if errors.Is(err, domain.ErrWorkQueueItemRequired) {
		return apierr.Conflict("WORK_QUEUE_ITEM_REQUIRED", "This work item is required by other work items. Remove their dependency links before deleting it.", nil)
	}
	if errors.Is(err, domain.ErrPublisherMissing) {
		return apierr.Invalid("WORKFLOW_PUBLISHER_REQUIRED", domain.ErrPublisherMissing.Error(), nil)
	}
	var issues workflow.InputIssues
	if errors.As(err, &issues) {
		return apierr.Invalid("WORKFLOW_INPUTS", issues.Error(), map[string]any{"inputIssues": issues})
	}
	if errors.Is(err, domain.ErrWorkQueueWorkflow) && errors.Is(err, domain.ErrTaskChanged) {
		return apierr.Conflict("WORKFLOW_READERS_CHANGED", "Workflow readers changed. Review the current settings before saving.", nil)
	}
	if errors.Is(err, domain.ErrWorkQueueDependency) || errors.Is(err, domain.ErrWorkQueueWorkflow) {
		return invalid(err)
	}
	if errors.Is(err, domain.ErrWorkQueueItemRetired) {
		return apierr.Conflict("WORK_QUEUE_ITEM_RETIRED", "This work item ID was retired. Use a new request ID for a new proposal.", nil)
	}
	if err != nil {
		message := err.Error()
		if strings.Contains(message, "UNIQUE constraint failed: work_queue_lanes.project_id, work_queue_lanes.name") {
			return apierr.Invalid("WORK_QUEUE_LANE_NAME_TAKEN", "A lane with that name already exists.", nil)
		}
		if strings.HasPrefix(message, "a project can have at most") || message == "agent settings exceed 64 KiB" {
			return invalid(err)
		}
	}
	if errors.Is(err, domain.ErrWorkQueueConflict) {
		return apierr.Conflict("WORK_QUEUE_CHANGED", "The queue changed. Refresh and try again.", nil)
	}
	return err
}

// Presets exposes the frozen task-agent profiles to a queue-owned session.
func (s *Service) Presets(ctx context.Context, id domain.SessionID) ([]domain.AgentPreset, bool, error) {
	i, found, err := s.d.Store.WorkQueueItemForSession(ctx, id)
	if err != nil || !found {
		return []domain.AgentPreset{}, false, err
	}
	out := i.Settings.TaskAgents
	if out == nil {
		out = []domain.AgentPreset{}
	}
	return out, true, nil
}

func (s *Service) validateReviewTarget(ctx context.Context, project domain.ProjectID, settings domain.WorkQueueSettings) error {
	if settings.Review == nil {
		return nil
	}
	if err := settings.Review.Validate(settings.TaskType); err != nil {
		return err
	}
	validator, ok := s.d.Runtime.(interface {
		ValidateReviewTarget(context.Context, domain.ProjectID, domain.ReviewLaunch) error
	})
	if !ok {
		return fmt.Errorf("PR target validation is unavailable on this host")
	}
	return validator.ValidateReviewTarget(ctx, project, *settings.Review)
}

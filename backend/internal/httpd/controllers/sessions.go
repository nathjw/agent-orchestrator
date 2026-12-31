package controllers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	previewutil "github.com/aoagents/agent-orchestrator/backend/internal/preview"
	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
	usagesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/usage"
	workflowsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/workspacewatch"
	"github.com/go-chi/chi/v5"
)

const (
	maxPromptLen      = 100 << 10
	maxMessageLen     = 4096
	maxModelLen       = 256
	maxDisplayNameLen = 100
	maxIdempotencyKey = 128

	// Attachment limits guard the daemon against oversized spawn bodies. Files
	// are pasted/dropped into the task brief and inlined as base64 in the JSON
	// body, so the caps are deliberately conservative.
	maxAttachments      = attachmentstore.MaxFiles
	maxAttachmentBytes  = attachmentstore.MaxFileBytes // 50 MiB per file, decoded
	maxAttachmentsBytes = 100 << 20                    // 100 MiB total, decoded
	// maxSpawnBodyBytes bounds the raw request body before it is decoded. The
	// per-attachment and total caps above only apply after the whole body is
	// materialized, so without this an oversized body (base64 inflates the
	// decoded total by ~4/3) would allocate in full first. Derived from the
	// decoded total plus headroom for the prompt and JSON envelope.
	maxSpawnBodyBytes = maxAttachmentsBytes*4/3 + (2 << 20)
	// maxSendBodyBytes is the /send equivalent of maxSpawnBodyBytes, sized off
	// maxAttachmentBytes (one attachment) rather than maxAttachmentsBytes
	// (spawn's up-to-eight): unlike spawn, a send carries at most one inline
	// attachment.
	maxSendBodyBytes = maxAttachmentBytes*4/3 + (2 << 20)
)

// blockedAttachmentMimes contains MIME types that are explicitly rejected for
// security reasons. SVG is excluded because it is XML that can carry active
// content (scripts/external entities).
var blockedAttachmentMimes = map[string]bool{
	"image/svg+xml": true,
}

// SessionService is the controller-facing session service contract.
type SessionService interface {
	List(ctx context.Context, filter sessionsvc.ListFilter) ([]domain.Session, error)
	ListPage(ctx context.Context, filter sessionsvc.ListFilter) (sessionsvc.ListPage, error)
	Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error)
	SpawnOrchestrator(ctx context.Context, projectID domain.ProjectID, clean bool, requestedMode domain.SessionMode, approval domain.PermissionMode) (domain.Session, error)
	Get(ctx context.Context, id domain.SessionID) (domain.Session, error)
	GetRecord(ctx context.Context, id domain.SessionID) (domain.SessionRecord, error)
	Restore(ctx context.Context, id domain.SessionID) (sessionsvc.RestoreOutcome, error)
	ExitAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ExitAgentOutcome, error)
	ResumeAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error)
	RequestKill(ctx context.Context, id domain.SessionID) (sessionmanager.KillResult, error)
	DeleteArtifacts(ctx context.Context, id domain.SessionID) error
	PresentArtifacts(ctx context.Context, id domain.SessionID, input domain.ArtifactPresentInput) (domain.ArtifactPresentResult, error)
	UnregisterArtifact(ctx context.Context, id domain.SessionID, path string) error
	RollbackSpawn(ctx context.Context, id domain.SessionID) (sessionsvc.RollbackOutcome, error)
	Cleanup(ctx context.Context, project domain.ProjectID) (sessionsvc.CleanupOutcome, error)
	Rename(ctx context.Context, id domain.SessionID, displayName string) error
	SetTerminateOnPRMerge(ctx context.Context, id domain.SessionID, terminate bool) (domain.Session, error)
	SetAutoInjectReview(ctx context.Context, id domain.SessionID, autoInject bool) (domain.Session, error)
	SetAutoInjectCI(ctx context.Context, id domain.SessionID, autoInject bool) (domain.Session, error)
	SetReviewerHarness(ctx context.Context, id domain.SessionID, harness domain.ReviewerHarness, config domain.AgentConfig) (domain.Session, error)
	SetAutoReview(ctx context.Context, id domain.SessionID, enabled bool) (domain.Session, error)
	Send(ctx context.Context, id domain.SessionID, message string, attachment *ports.SpawnAttachment) error
	DelegateTask(ctx context.Context, in sessionsvc.DelegateTaskInput) (sessionsvc.DelegateTaskOutcome, error)
	PrepareTask(ctx context.Context, projectID domain.ProjectID) (string, error)
	CancelTaskPreparation(ctx context.Context, token string) error
	ListPRListing(ctx context.Context, id domain.SessionID) (sessionsvc.PRListing, error)
	ClaimPR(ctx context.Context, id domain.SessionID, ref string, opts sessionsvc.ClaimPROptions) (sessionsvc.ClaimPRResult, error)
	StageAttachments(ctx context.Context, id domain.SessionID, attachments []ports.SpawnAttachment) ([]string, error)
	WorkspaceWatchPaths(ctx context.Context, id domain.SessionID) ([]string, error)
	GetWorkspaceManifest(ctx context.Context, id domain.SessionID) (sessionsvc.WorkspaceManifest, error)
	RefreshWorkspaceManifest(ctx context.Context, id domain.SessionID) (sessionsvc.WorkspaceManifest, error)
	ReconcileWorkspaceManifest(ctx context.Context, id domain.SessionID) (sessionsvc.WorkspaceManifest, error)
	GetWorkspaceHistory(ctx context.Context, id domain.SessionID, view sessionsvc.WorkspaceView) (sessionsvc.WorkspaceHistory, error)
	ListWorkspaceBranches(ctx context.Context, id domain.SessionID) (sessionsvc.WorkspaceBranches, error)
	ListWorkspacePaths(ctx context.Context, id domain.SessionID) ([]string, bool, error)
	ListWorkspaceFiles(ctx context.Context, id domain.SessionID) (sessionsvc.WorkspaceFiles, error)
	GetWorkspaceFile(ctx context.Context, id domain.SessionID, path string, section sessionsvc.WorkspaceFileSection) (sessionsvc.WorkspaceFileDetail, error)
	GetWorkspaceFileAtCommit(ctx context.Context, id domain.SessionID, path, commitSHA string) (sessionsvc.WorkspaceFileDetail, error)
	UpdateWorkspaceFile(ctx context.Context, id domain.SessionID, input sessionsvc.UpdateWorkspaceFileInput) (sessionsvc.WorkspaceFileDetail, error)
	ListPRFiles(ctx context.Context, id domain.SessionID, number int, sourceURL string) (sessionsvc.PRFiles, error)
	GetPRFile(ctx context.Context, id domain.SessionID, number int, sourceURL, path string, previousPath *string) (sessionsvc.WorkspaceFileDetail, error)
	GetPRFileAtCommit(ctx context.Context, id domain.SessionID, number int, sourceURL, path, commitSHA string) (sessionsvc.WorkspaceFileDetail, error)
	GetPRFileRevision(ctx context.Context, id domain.SessionID, number int, sourceURL, path string, side sessionsvc.WorkspaceFileBlobSide) (sessionsvc.WorkspaceFileRevision, error)
	GetPRFileRevisionAtCommit(ctx context.Context, id domain.SessionID, number int, sourceURL, path string, side sessionsvc.WorkspaceFileBlobSide, commitSHA string) (sessionsvc.WorkspaceFileRevision, error)
	GetWorkspaceFileBlob(ctx context.Context, id domain.SessionID, path string, side sessionsvc.WorkspaceFileBlobSide) (sessionsvc.WorkspaceFileBlob, error)
	GetWorkspaceDiffs(ctx context.Context, id domain.SessionID, input sessionsvc.WorkspaceDiffInput) (sessionsvc.WorkspaceDiffs, error)
	GetWorkspaceFileRevision(ctx context.Context, id domain.SessionID, path string, scope sessionsvc.WorkspaceDiffScope, side sessionsvc.WorkspaceFileBlobSide, workspaceVersion, expectedRevision string) (sessionsvc.WorkspaceFileRevision, error)
	GetWorkspaceSelectionFileRevision(ctx context.Context, id domain.SessionID, input sessionsvc.WorkspaceSelectionRevisionInput) (sessionsvc.WorkspaceFileRevision, error)
	GetWorkspaceSnapshotBlob(ctx context.Context, id domain.SessionID, input sessionsvc.WorkspaceSelectionRevisionInput) (sessionsvc.WorkspaceFileBlob, error)
	GetWorkspaceSnapshotFile(ctx context.Context, id domain.SessionID, input sessionsvc.WorkspaceSelectionRevisionInput) (sessionsvc.WorkspaceFileDetail, error)
	ListWorkspaceSnapshotTree(ctx context.Context, id domain.SessionID, input sessionsvc.WorkspaceSelectionRevisionInput, filter string) (sessionsvc.WorkspaceTree, error)
	GetWorkspaceCommitSelection(ctx context.Context, id domain.SessionID, view sessionsvc.WorkspaceView, commitSHAs []string, workspaceVersion string) (sessionsvc.WorkspaceCommitSelection, error)
	SearchWorkspaceFiles(ctx context.Context, id domain.SessionID, query, cursor string, limit int) (sessionsvc.WorkspaceFileSearch, error)
	SearchWorkspaceContent(ctx context.Context, id domain.SessionID, query string) ([]sessionsvc.WorkspaceContentHit, error)
	ResolveWorkspacePath(ctx context.Context, id domain.SessionID, rawPath string) (sessionsvc.WorkspacePathResolution, error)
	ListWorkspaceTree(ctx context.Context, id domain.SessionID, path string) (sessionsvc.WorkspaceTree, error)
	InvalidateWorkspaceCache(id domain.SessionID)
	Pin(ctx context.Context, id domain.SessionID) (domain.Session, error)
	Unpin(ctx context.Context, id domain.SessionID) (domain.Session, error)
}

type sessionMessageOptionsSender interface {
	SendWithOptions(ctx context.Context, id domain.SessionID, message string, attachment *ports.SpawnAttachment, options ports.MessageDeliveryOptions) error
}

// ActivityRecorder applies an agent activity-state signal to a session. It is
// satisfied directly by *lifecycle.Manager: an activity signal is a pure
// lifecycle reduction (no runtime/workspace teardown), so it bypasses
// SessionService rather than threading a no-op passthrough through the session
// manager.
type ActivityRecorder interface {
	ApplyActivitySignal(ctx context.Context, id domain.SessionID, s ports.ActivitySignal) error
}

// PRRefresher re-reads a session's pull requests early, when a local signal
// says they probably just changed on the provider.
type PRRefresher interface {
	RequestSessionRefresh(id domain.SessionID)
}

// SessionCapabilityValidator verifies the daemon-issued token injected only
// into the owning worker session.
type SessionCapabilityValidator interface {
	Valid(sessionID domain.SessionID, token, verifier string) bool
}

// UsageHookRecorder consumes transcript metadata from the same native hook
// callback without changing activity-state semantics.
type UsageHookRecorder interface {
	RecordHook(ctx context.Context, id domain.SessionID, signal usagesvc.HookSignal) error
}

// SessionsController owns the session routes. Nil keeps routes registered but
// returns OpenAPI-backed 501s.
type SessionsController struct {
	Workflows      *workflowsvc.Coordinator
	TaskGroups     TaskGroupStore
	MemorySettings SettingsService
	AutoMerge      TaskAutoMergeStore
	Insights       SessionInsightsService
	Budgets        *taskbudget.Service
	Svc            SessionService
	Projects       interface {
		Get(context.Context, domain.ProjectID) (projectsvc.GetResult, error)
	}
	Activity  ActivityRecorder
	PRRefresh PRRefresher

	DataDir     string
	Usage       UsageHookRecorder
	Attachments *attachmentstore.Store
	// ArtifactVersions serves artifact version history; nil leaves those routes unimplemented.
	ArtifactVersions ArtifactVersionService
}

// Register mounts the session routes on the supplied router.
func (c *SessionsController) Register(r chi.Router) {
	r.Get("/sessions", c.list)
	r.Get("/projects/{projectId}/task-groups", c.groups)
	r.Get("/projects/{projectId}/task-groups/costs", c.groupCosts)
	r.Get("/projects/{projectId}/task-groups/{groupId}/costs", c.groupCosts)
	r.Get("/projects/{projectId}/task-groups/{groupId}/preview/{sessionId}", c.groupBudget)
	r.Put("/projects/{projectId}/task-groups/{groupId}/cost-limit", c.groupBudget)
	r.Post("/projects/{projectId}/task-groups/{groupId}/resume", c.groupBudget)
	r.Post("/projects/{projectId}/task-groups", c.groups)
	r.Put("/projects/{projectId}/task-groups/{groupId}", c.groups)
	r.Delete("/projects/{projectId}/task-groups/{groupId}", c.groups)
	r.Put("/projects/{projectId}/tasks/{sessionId}/group", c.membership)
	r.Get("/sessions/{sessionId}/memory-context", c.memoryContext)
	r.Get("/sessions/{sessionId}/memory-file", c.memoryFile)
	r.Get("/usage/tasks", c.taskUsage)
	r.Get("/sessions/{sessionId}/auto-merge", c.taskAutoMerge)
	r.Put("/sessions/{sessionId}/auto-merge", c.taskAutoMerge)
	r.Get("/sessions/{sessionId}/cost-limit", c.taskCostLimit)
	r.Put("/sessions/{sessionId}/cost-limit", c.taskCostLimit)
	r.Get("/settings/harness-costs", c.harnessCostSettings)
	r.Put("/settings/harness-costs", c.harnessCostSettings)
	r.Post("/sessions", c.spawn)
	r.Post("/sessions/cleanup", c.cleanup)
	r.Post("/sessions/stop-agents", c.stopAgents)
	r.Get("/sessions/{sessionId}", c.get)
	r.Get("/sessions/{sessionId}/context", c.sessionContext)
	r.Get("/sessions/{sessionId}/chat-costs", c.chatCosts)
	r.Get("/reviews/{reviewId}/chat-costs", c.chatCosts)
	r.Get("/sessions/{sessionId}/timeline", c.sessionTimeline)
	r.Get("/reviews/{reviewId}/context", c.sessionContext)
	r.Get("/reviews/{reviewId}/timeline", c.sessionTimeline)
	r.Get("/sessions/{sessionId}/task-agents", c.taskAgents)
	r.Patch("/sessions/{sessionId}/task-agent", c.manageTaskAgent)
	r.Get("/sessions/{sessionId}/task-agent/terminal-history", c.taskAgentTerminalHistory)
	r.Get("/sessions/{sessionId}/preview/files/*", c.previewFile)
	r.Get("/sessions/{sessionId}/artifact-files/*", c.artifactFile)
	r.Delete("/sessions/{sessionId}/artifact-files", c.deleteArtifactFile)
	r.Put("/sessions/{sessionId}/artifact-files", c.updateArtifactFile)
	r.Post("/sessions/{sessionId}/artifact-registrations", c.registerArtifacts)
	r.Get("/sessions/{sessionId}/artifact-versions", c.listArtifactVersions)
	r.Get("/sessions/{sessionId}/artifact-versions/{version}", c.getArtifactVersion)
	r.Post("/sessions/{sessionId}/artifact-versions/restore", c.restoreArtifactVersion)
	r.Post("/sessions/{sessionId}/artifact-versions/sync", c.syncArtifactVersions)
	r.Post("/sessions/{sessionId}/attachments", c.stageAttachments)
	r.Post("/sessions/{sessionId}/conversation/file-references/resolve", c.resolveFileReference)
	r.Get("/sessions/{sessionId}/workspace/manifest", c.getWorkspaceManifest)
	r.Get("/sessions/{sessionId}/workspace/history", c.getWorkspaceHistory)
	r.Post("/sessions/{sessionId}/workspace/history/selection", c.getWorkspaceCommitSelection)
	r.Get("/sessions/{sessionId}/workspace/branches", c.listWorkspaceBranches)
	r.Get("/sessions/{sessionId}/workspace/paths", c.listWorkspacePaths)
	r.Get("/sessions/{sessionId}/workspace/files", c.listWorkspaceFiles)
	r.Get("/sessions/{sessionId}/workspace/file", c.getWorkspaceFile)
	r.Put("/sessions/{sessionId}/workspace/file", c.updateWorkspaceFile)
	r.Get("/sessions/{sessionId}/workspace/file/blob", c.getWorkspaceFileBlob)
	r.Post("/sessions/{sessionId}/workspace/diffs", c.getWorkspaceDiffs)
	r.Get("/sessions/{sessionId}/workspace/file/revision", c.getWorkspaceFileRevision)
	r.Get("/sessions/{sessionId}/workspace/search", c.searchWorkspaceFiles)
	r.Get("/sessions/{sessionId}/workspace/search/content", c.searchWorkspaceContent)
	r.Get("/sessions/{sessionId}/workspace/resolve", c.resolveWorkspacePath)
	r.Get("/sessions/{sessionId}/workspace/linked-worktree", c.linkedWorkspaceFiles)
	r.Get("/sessions/{sessionId}/workspace/tree", c.listWorkspaceTree)
	r.Get("/sessions/{sessionId}/pr/{prNumber}/files", c.listPRFiles)
	r.Get("/sessions/{sessionId}/pr/{prNumber}/file", c.getPRFile)
	r.Get("/sessions/{sessionId}/pr/{prNumber}/file/revision", c.getPRFileRevision)
	r.Get("/sessions/{sessionId}/pr", c.listPRs)
	r.Post("/sessions/{sessionId}/pr/claim", c.claimPR)
	r.Patch("/sessions/{sessionId}", c.rename)
	r.Delete("/sessions/{sessionId}", c.deleteSession)
	r.Patch("/sessions/{sessionId}/merge-policy", c.setMergePolicy)
	r.Patch("/sessions/{sessionId}/auto-inject-review", c.setAutoInjectReviewPolicy)
	r.Patch("/sessions/{sessionId}/auto-inject-ci", c.setAutoInjectCIPolicy)
	r.Put("/sessions/{sessionId}/reviewer", c.setReviewer)
	r.Put("/sessions/{sessionId}/auto-review", c.setAutoReview)
	r.Post("/sessions/{sessionId}/restore", c.restore)
	r.Post("/sessions/{sessionId}/exit-agent", c.exitAgent)
	r.Post("/sessions/{sessionId}/resume-agent", c.resumeAgent)
	r.Get("/sessions/{sessionId}/interface-transition", c.interfaceTransitionStatus)
	r.Get("/sessions/{sessionId}/cost", c.sessionCost)
	r.Post("/sessions/{sessionId}/interface-transition", c.startInterfaceTransition)
	r.Delete("/sessions/{sessionId}/interface-transition", c.cancelInterfaceTransition)
	r.Put("/sessions/{sessionId}/interface-transition/{transitionId}/notice-acknowledgement", c.acknowledgeInterfaceTransitionNotice)
	r.Post("/sessions/{sessionId}/archive-completed", c.archiveCompleted)
	r.Get("/task-types", c.taskTypes)
	r.Get("/standalone/launch", c.standaloneLaunch)
	r.Get("/standalone/receipts/{clientRequestId}", c.standaloneLaunch)
	r.Get("/projects/{projectId}/task-launch", c.taskLaunch)
	r.Get("/projects/{projectId}/task-receipts/{clientRequestId}", c.taskLaunch)
	r.Get("/projects/{projectId}/workflows", c.workflowAPI)
	r.Post("/projects/{projectId}/workflows", c.workflowAPI)
	r.Post("/projects/{projectId}/workflows/templates", c.workflowTemplates)
	r.Post("/projects/{projectId}/workflows/simulate", c.simulationHandler())
	r.Post("/projects/{projectId}/workflows/manage", c.manageWorkflow)
	r.Post("/projects/{projectId}/workflows/activity", c.workflowActivity)
	r.Get("/sessions/{sessionId}/workflow/run", c.workflowAPI)
	r.Post("/sessions/{sessionId}/workflow/run", c.workflowAPI)
	r.Post("/sessions/{sessionId}/workflow/agent", c.workflowAgent)
	r.Post("/sessions/{sessionId}/workflow/agent/artifact", c.workflowAgentArtifact)
	r.Get("/inbox", c.inbox)
	r.Get("/sessions/{sessionId}/workflow", c.taskWorkflow)
	r.Patch("/sessions/{sessionId}/workflow/review-settings", c.reviewSettings)
	r.Post("/sessions/{sessionId}/workflow", c.taskCommand)
	r.Post("/sessions/{sessionId}/workflow/implement", c.switchToImplementation)
	r.Post("/sessions/{sessionId}/workflow/deliver", c.deliverPlanningResult)
	r.Post("/sessions/{sessionId}/workflow/recover", c.recoverTaskOperation)
	r.Post("/sessions/{sessionId}/kill", c.kill)
	r.Post("/sessions/{sessionId}/rollback", c.rollback)
	r.Post("/sessions/{sessionId}/send", c.send)
	r.Post("/sessions/{sessionId}/activity", c.activity)
	r.Post("/sessions/{sessionId}/pin", c.pin)
	r.Delete("/sessions/{sessionId}/pin", c.unpin)
	r.Get("/orchestrators", c.listOrchestrators)
	r.Post("/orchestrators", c.spawnOrchestrator)
	r.Post("/orchestrators/delegate", c.delegateTask)
	r.Post("/projects/{id}/tasks/prepare", c.prepareTask)
	r.Delete("/task-preparations/{token}", c.cancelTaskPreparation)
	r.Get("/orchestrators/{id}", c.getOrchestrator)
	r.Post("/orchestrators/{id}/remind", c.remindOrchestrator)
}

// RegisterStreams mounts long-lived session streams outside the REST timeout
// middleware. Worktree and artifact notifications remain active only while a
// client is actually viewing that session's files or artifacts.
func (c *SessionsController) RegisterStreams(r chi.Router) {
	r.Get("/sessions/{sessionId}/workspace/events", c.streamWorkspaceChanges)
	r.Get("/sessions/{sessionId}/artifact-events", c.streamArtifactChanges)
}

func (c *SessionsController) list(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions")
		return
	}
	filter, err := parseSessionListFilter(r)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", err.Error(), nil)
		return
	}
	page, err := c.Svc.ListPage(r.Context(), filter)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ListSessionsResponse{
		Sessions:   sessionViews(r, page.Sessions, filter.Compact),
		NextCursor: page.NextCursor,
		TaskCounts: page.TaskCounts,
		Archived:   archiveSummaryView(page.Archived),
	})
}

func archiveSummaryView(in *sessionsvc.ArchiveSummary) *SessionArchiveSummary {
	if in == nil {
		return nil
	}
	byProject := make(map[string]int, len(in.ByProject))
	for project, count := range in.ByProject {
		byProject[string(project)] = count
	}
	return &SessionArchiveSummary{Total: in.Total, ByProject: byProject}
}

func (c *SessionsController) spawn(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions")
		return
	}
	// Bound the body before decoding: this route is served on the LAN listener
	// (AO Mobile), not just loopback, and the attachment caps only run after the
	// whole body is decoded. MaxBytesReader stops the read past the limit so an
	// oversized base64 payload can't allocate in full first.
	r.Body = http.MaxBytesReader(w, r.Body, maxSpawnBodyBytes)
	var in SpawnSessionRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	standaloneRequest := in.ProjectID == "" && in.TaskParentID == "" && in.ClientRequestID != ""
	if (in.AutoReview != nil || in.Reviewers != nil || in.ExpectedMemoryKey != "" || in.ExpectedApprovalMode != "" || standaloneRequest) && !allowLaunchControl(w, r) {
		return
	}
	pairedTask := pairedDevice(r.Context()) && launchOperator(r) &&
		strings.TrimSpace(string(in.ProjectID)) != "" && in.ProjectID != "__standalone__" &&
		in.TaskParentID == "" && in.ParentSessionID == "" && (in.Kind == "" || in.Kind == domain.KindWorker) &&
		in.TaskType.WithDefault() == domain.TaskImplementation && in.Review == nil && in.Harness.IsKnown() &&
		in.ExpectedLaunchKey != "" && in.WorkflowReaderKey != ""
	if in.AutoReview != nil || in.Reviewers != nil {
		if !pairedDevice(r.Context()) {
			envelope.WriteAPIError(w, r, 403, "forbidden", "DEVICE_REQUIRED", "A paired device is required", nil)
			return
		}
		if !pairedTask {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_AUTOMATION", "Review the worker, workflow and PR settings for a direct project Implementation task", nil))
			return
		}
		if rows := in.Reviewers; rows != nil && (len(rows) == 0 || !rows[0].Harness.IsKnown() ||
			rows[0].AgentConfig.Validate() != nil || domain.ValidateAdditionalReviewers(rows[1:]) != nil) {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_REVIEW_SETTINGS", "Choose a primary reviewer and up to eight supporting reviewers", nil))
			return
		}
	}
	if (in.WorkflowPublisher != nil || in.WorkflowPanelKey != "") && !allowWorkflowPublisher(w, r) {
		return
	}
	if err := in.TaskType.ValidateWorkflow(in.WorkflowRef); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_WORKFLOW", err.Error(), nil)
		return
	}
	if err := in.TaskType.ValidateCreation(); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil))
		return
	}
	if err := in.Review.Validate(in.TaskType); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_REVIEW_SETTINGS", err.Error(), nil))
		return
	}
	if err := in.TaskType.ValidateAutomation(in.AutoReview != nil && *in.AutoReview, in.AutoMerge, false, false); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil))
		return
	}
	if err := domain.ValidateMaxCost(in.MaxCostUSD); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_COST_LIMIT", err.Error(), nil))
		return
	}

	if !validClientRequestID(in.ClientRequestID) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_CLIENT_REQUEST_ID", "clientRequestId must be 1-128 visible characters", nil)
		return
	}
	if !validateDirectNotificationPolicy(w, r, string(in.ParentSessionID), in.NotificationPolicy, false) {
		return
	}
	mode, err := domain.ParseSessionMode(string(in.Mode))
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "SESSION_MODE_INVALID", err.Error(), nil)
		return
	}
	in.Mode = mode
	if in.ExpectedApprovalMode != "" && !pairedDevice(r.Context()) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "DEVICE_REQUIRED", "A paired device is required", nil)
		return
	}
	if in.ExpectedApprovalMode != "" && (!in.ExpectedApprovalMode.Valid() || mode != domain.SessionModeChat ||
		in.TaskParentID != "" || in.ParentSessionID != "" || (in.Kind != "" && in.Kind != domain.KindWorker) ||
		in.ClientRequestID == "" || (!standaloneRequest && in.ExpectedLaunchKey == "")) {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_APPROVAL_MODE", "Expected approval mode requires a direct Chat launch", nil))
		return
	}
	if !in.ApprovalMode.Valid() {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_APPROVAL_MODE", "approvalMode is invalid", nil)
		return
	}
	if err := in.TaskType.ValidateKind(in.Kind); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil))
		return
	}
	if !in.RequestedOutput.Valid() {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_REQUESTED_OUTPUT", "requestedOutput must be artifact, plan, exploration, work_proposals or omitted", nil)
		return
	}
	if len(in.Prompt) > maxPromptLen {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "PROMPT_TOO_LONG", "Prompt must be 100 KiB or fewer", nil)
		return
	}
	// displayName is optional at the API (the desktop new-task dialog omits it
	// and the read model falls back to the session id). `ao spawn` makes it
	// required CLI-side. When present, it is held to the same length cap here so
	// a direct API call cannot exceed it.
	displayName := strings.TrimSpace(in.DisplayName)
	if utf8.RuneCountInString(displayName) > maxDisplayNameLen {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "DISPLAY_NAME_TOO_LONG", fmt.Sprintf("displayName must be %d characters or fewer", maxDisplayNameLen), nil)
		return
	}
	if in.Kind == "" {
		in.Kind = domain.KindWorker
	}
	attachments, attachErr := decodeSpawnAttachments(in.Attachments)
	if attachErr != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", attachErr.code, attachErr.message, nil)
		return
	}
	requestHash := ""
	if in.ClientRequestID != "" {
		keyless := in
		keyless.ClientRequestID = ""
		keyless.Attachments = nil
		requestHash = clientRequestFingerprint("session", keyless, attachments)
	}
	accountID := strings.TrimSpace(in.AccountID)
	if in.ExpectedDefaultAccountID != "" {
		if accountID != "" || strings.TrimSpace(in.ExpectedDefaultAccountID) != in.ExpectedDefaultAccountID {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_ACCOUNT", "Choose a default or an explicit account", nil))
			return
		}
		accountID = in.ExpectedDefaultAccountID
	}
	if in.WorkflowReaderKey != "" && in.WorkflowRef == "" && (in.TaskType.WithDefault() != domain.TaskImplementation || in.Kind != domain.KindWorker || in.TaskParentID != "") {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_WORKFLOW", "Reader settings require a workflow", nil))
		return
	}
	// A standalone worker has no project to start in the background.
	async := in.Async && in.ProjectID != ""
	sess, promptBytes, systemPromptBytes, err := c.Svc.Spawn(r.Context(), ports.SpawnConfig{
		ExpectedApprovalMode: in.ExpectedApprovalMode,
		ExpectedMemoryKey:    in.ExpectedMemoryKey,
		PairedTaskLaunch:     pairedTask,
		TaskReviewers:        in.Reviewers,
		ExpectedLaunchKey:    in.ExpectedLaunchKey,
		WorkflowReaderKey:    in.WorkflowReaderKey,
		UseMemoriesOverride:  in.UseMemories,
		Review:               in.Review,
		WorkflowPanelKey:     in.WorkflowPanelKey,
		WorkflowPublisher:    in.WorkflowPublisher,
		WorkflowRef:          in.WorkflowRef,
		TaskType:             in.TaskType,
		AutoReviewOverride:   in.AutoReview,
		AutoMergeEnabled:     in.AutoMerge,
		TaskGroup:            in.TaskGroup,
		MaxCostUSD:           in.MaxCostUSD,
		TaskParentID:         in.TaskParentID,
		ProjectID:            in.ProjectID,
		IssueID:              in.IssueID,
		ParentSessionID:      in.ParentSessionID,
		TrackerProvider:      in.TrackerProvider,
		Kind:                 in.Kind,
		Harness:              in.Harness,
		Branch:               in.Branch,
		BaseBranch:           strings.TrimSpace(in.BaseBranch),
		RequestedMode:        in.Mode,
		Prompt:               in.Prompt,
		RequestedOutput:      in.RequestedOutput,
		DisplayName:          displayName,
		DisplayNameExplicit:  in.DisplayNameExplicit && displayName != "",
		Attachments:          attachments,
		AgentConfig:          ports.AgentConfig{Model: in.Model, Effort: in.Effort, Permissions: in.ApprovalMode},
		EffortOverride:       in.EffortOverride || strings.TrimSpace(in.Effort) != "",
		AgentAccountID:       accountID,
		PinNewSessionAccount: in.ExpectedDefaultAccountID != "",
		ClientRequestID:      in.ClientRequestID,
		ClientRequestHash:    requestHash,
		Async:                async,
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusCreated, SpawnSessionResponse{Session: sessionView(r, sess), PromptBytes: promptBytes, SystemPromptBytes: systemPromptBytes})
}

// attachmentError carries a client-facing API error code + message for a
// rejected attachment payload.
type attachmentError struct {
	code    string
	message string
}

// extensionForMimeType returns a file extension for a MIME type. For known
// MIME types, it returns a standard extension. For unknown types, it attempts
// to extract a reasonable extension from the MIME type, or falls back to ".bin".
func extensionForMimeType(mimeType string) string {
	mimeType = strings.ToLower(strings.TrimSpace(mimeType))

	// Preferred extensions for MIME types with multiple options
	preferredExts := map[string]string{
		"image/jpeg":      ".jpg",
		"image/jpg":       ".jpg",
		"text/plain":      ".txt",
		"video/quicktime": ".mov",
	}

	// Check if we have a preferred extension for this MIME type
	if pref, ok := preferredExts[mimeType]; ok {
		return pref
	}

	// Try the standard mime package
	exts, err := mime.ExtensionsByType(mimeType)
	if err == nil && len(exts) > 0 {
		// Prefer common extensions when available
		for _, ext := range exts {
			switch ext {
			case ".jpg", ".jpeg", ".png", ".gif", ".pdf", ".txt", ".json", ".xml", ".html", ".css", ".js", ".md", ".zip", ".tar", ".gz":
				return ext
			}
		}
		return exts[0] // Return the primary extension if no preferred match
	}

	// Fallback: extract from the MIME type itself
	// e.g., "application/pdf" -> ".pdf", "text/plain" -> ".plain"
	parts := strings.SplitN(mimeType, "/", 2)
	if len(parts) == 2 {
		subtype := parts[1]
		// Handle common suffixes like "+xml", "+json"
		if idx := strings.Index(subtype, "+"); idx >= 0 {
			subtype = subtype[:idx]
		}
		return "." + subtype
	}

	// Ultimate fallback for unknown MIME types
	return ".bin"
}

// decodeAttachment validates and base64-decodes a single inline file
// attachment shared by spawn, delegate, stage, send, and chat requests, enforcing
// the blocked-MIME-type rule and the caller's per-file cap. Callers handling multiple
// attachments are responsible for the count and total-size caps.
func decodeAttachment(a AttachmentInput, maxBytes int) (ports.SpawnAttachment, *attachmentError) {
	mimeType := strings.ToLower(strings.TrimSpace(a.MimeType))
	if blockedAttachmentMimes[mimeType] {
		return ports.SpawnAttachment{}, &attachmentError{"UNSUPPORTED_ATTACHMENT_TYPE", "unsupported attachment type"}
	}
	ext := extensionForMimeType(mimeType)
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(a.Data))
	if err != nil {
		return ports.SpawnAttachment{}, &attachmentError{"INVALID_ATTACHMENT_DATA", "attachment data is not valid base64"}
	}
	if len(data) == 0 {
		return ports.SpawnAttachment{}, &attachmentError{"INVALID_ATTACHMENT_DATA", "attachment is empty"}
	}
	if len(data) > maxBytes {
		return ports.SpawnAttachment{}, &attachmentError{"ATTACHMENT_TOO_LARGE", "attachment is too large"}
	}
	return ports.SpawnAttachment{Ext: ext, Data: data}, nil
}

func decodeSpawnAttachments(in []AttachmentInput) ([]ports.SpawnAttachment, *attachmentError) {
	return decodeAttachments(in, maxAttachmentBytes, maxAttachmentsBytes)
}

// decodeAttachments enforces the caller's count and size caps, accepting any
// MIME type except explicitly blocked ones (e.g., SVG).
func decodeAttachments(in []AttachmentInput, maxFileBytes, maxTotalBytes int) ([]ports.SpawnAttachment, *attachmentError) {
	if len(in) == 0 {
		return nil, nil
	}
	if len(in) > maxAttachments {
		return nil, &attachmentError{"TOO_MANY_ATTACHMENTS", "too many attachments"}
	}
	out := make([]ports.SpawnAttachment, 0, len(in))
	total := 0
	for _, a := range in {
		attachment, err := decodeAttachment(a, maxFileBytes)
		if err != nil {
			return nil, err
		}
		total += len(attachment.Data)
		if total > maxTotalBytes {
			return nil, &attachmentError{"ATTACHMENTS_TOO_LARGE", "attachments are too large"}
		}
		out = append(out, attachment)
	}
	return out, nil
}

func (c *SessionsController) get(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}")
		return
	}
	sess, err := c.Svc.Get(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, sess)})
}

func (c *SessionsController) previewFile(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/preview/files/*")
		return
	}
	sess, err := c.Svc.Get(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	assetPath, err := wildcardPath(r)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "PREVIEW_NOT_FOUND", "Preview not found", nil)
		return
	}
	if r.URL.Query().Get("source") == "artifact" {
		if version := r.URL.Query().Get(artifactVersionQuery); version != "" {
			c.serveArtifactVersionFile(w, r, sess, assetPath, version)
			return
		}
		c.serveRootedPreviewFile(w, r, sess.Metadata.ArtifactDir, assetPath)
		return
	}
	if name, ok := attachmentstore.NameFromWorkspacePath(assetPath); ok && c.Attachments != nil {
		file, info, openErr := c.Attachments.Open(r.Context(), sess.ID, name)
		if openErr == nil {
			defer func() { _ = file.Close() }()
			serveOpenedPreviewFile(w, r, file, info, assetPath)
			return
		}
	}
	c.serveRootedPreviewFile(w, r, sess.Metadata.WorkspacePath, assetPath)
}

// inlineArtifactOrigin serves the session's artifact directory on its inline
// origin, the one the chat thread frames an HTML artifact from: the request
// path is the artifact path, files only, read-only, in the inline sandbox.
func (c *SessionsController) inlineArtifactOrigin(w http.ResponseWriter, r *http.Request, id domain.SessionID) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		envelope.WriteAPIError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "METHOD_NOT_ALLOWED",
			r.Method+" not allowed on an artifact origin", nil)
		return
	}
	if c.Svc == nil {
		writeArtifactFileNotFound(w, r)
		return
	}
	// The session read fills in the default artifact directory for a row
	// stored without one.
	sess, err := c.Svc.Get(r.Context(), id)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	asset := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	serveArtifactFile(w, r, inlineArtifactContentSecurityPolicy, sess.Metadata.ArtifactDir, asset)
}

// PreviewOrigin serves a workspace preview from its isolated *.localhost
// origin. It returns false when the request host is not a preview origin so the
// daemon router can continue handling its normal API and control surfaces.
//
// Workspace origins serve paths relative to the workspace root; artifact origins
// use the artifact directory. Neither depends on session preview metadata.
func (c *SessionsController) PreviewOrigin(w http.ResponseWriter, r *http.Request) bool {
	if id, ok := previewutil.SessionIDFromInlineArtifactHost(r.Host); ok {
		c.inlineArtifactOrigin(w, r, id)
		return true
	}
	id, artifactOrigin := previewutil.SessionIDFromArtifactHost(r.Host)
	if !artifactOrigin {
		var ok bool
		id, ok = previewutil.SessionIDFromHost(r.Host)
		if !ok {
			return false
		}
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		envelope.WriteAPIError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "METHOD_NOT_ALLOWED",
			r.Method+" not allowed on preview origin", nil)
		return true
	}
	if c.Svc == nil {
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "PREVIEW_NOT_FOUND", "Preview not found", nil)
		return true
	}
	sess, err := c.Svc.Get(r.Context(), id)
	if err != nil {
		envelope.WriteError(w, r, err)
		return true
	}
	if artifactOrigin {
		// The host alone declares scope on this origin, so the request path
		// is served verbatim from ArtifactDir: there is no marker to strip
		// and nothing a real workspace path could collide with.
		asset := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if version := r.URL.Query().Get(artifactVersionQuery); version != "" {
			c.serveArtifactVersionFile(w, r, sess, asset, version)
			return true
		}
		c.serveRootedPreviewFile(w, r, sess.Metadata.ArtifactDir, asset)
		return true
	}
	c.serveRootedPreviewFile(w, r, sess.Metadata.WorkspacePath, strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/"))
	return true
}

// serveRootedPreviewFile is the single serving path for both the file API
// route and isolated preview origins. OpenRoot keeps symlink traversal and the
// subsequent read on the same workspace-confined file handle.
func (c *SessionsController) serveRootedPreviewFile(w http.ResponseWriter, r *http.Request, rootPath, assetPath string) {
	file, info, clean, err := previewutil.OpenWorkspaceFile(rootPath, assetPath)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "PREVIEW_FILE_NOT_FOUND", "Preview file not found", nil)
		return
	}
	defer func() { _ = file.Close() }()
	serveOpenedPreviewFile(w, r, file, info, clean)
}

func serveOpenedPreviewFile(w http.ResponseWriter, r *http.Request, file *os.File, info fs.FileInfo, clean string) {
	sandboxAPIPreview(w, r)

	if !previewutil.IsMarkdownPath(clean) || previewRawRequested(r) {
		// Last-Modified alone cannot distinguish replacements within one second.
		w.Header().Set("ETag", fmt.Sprintf(`"%d-%d"`, info.Size(), info.ModTime().UnixNano()))
		w.Header().Set("Access-Control-Expose-Headers", "ETag")
		w.Header().Set("Cache-Control", "private, no-cache")
		http.ServeContent(w, r, info.Name(), info.ModTime(), file)
		return
	}

	source, err := io.ReadAll(file)
	if err != nil {
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "PREVIEW_FILE_NOT_FOUND", "Preview file not found", nil)
		return
	}
	rendered, err := previewutil.RenderMarkdown(source, filepath.Base(clean))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method != http.MethodHead {
		_, _ = w.Write(rendered) //nolint:gosec // G705: API documents are sandboxed; isolated previews have no daemon API authority
	}
}

// API URLs must not give workspace HTML, Markdown or SVG the API's
// origin. The sandbox permits scripts/forms but deliberately omits same-origin.
// Normal isolated preview origins retain their own module/asset behavior.
func sandboxAPIPreview(w http.ResponseWriter, r *http.Request) {
	if _, ok := previewutil.SessionIDFromHost(r.Host); ok {
		return
	}
	if _, ok := previewutil.SessionIDFromArtifactHost(r.Host); ok {
		return
	}
	if _, ok := previewutil.SessionIDFromInlineArtifactHost(r.Host); ok {
		return
	}
	w.Header().Add("Content-Security-Policy", "sandbox allow-scripts allow-forms")
	w.Header().Set("X-AO-Preview-API-Sandbox", "1")
	w.Header().Set("X-Content-Type-Options", "nosniff")
}

func previewRawRequested(r *http.Request) bool {
	raw := r.URL.Query().Get("raw")
	if raw == "" {
		return false
	}
	enabled, err := strconv.ParseBool(raw)
	return err == nil && enabled
}

func (c *SessionsController) listWorkspacePaths(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/paths")
		return
	}
	paths, truncated, err := c.Svc.ListWorkspacePaths(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ListWorkspacePathsResponse{Paths: paths, Truncated: truncated})
}

func (c *SessionsController) listWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/files")
		return
	}
	files, err := c.Svc.ListWorkspaceFiles(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceFilesResponse(files))
}

func (c *SessionsController) getWorkspaceManifest(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/manifest")
		return
	}
	manifest, err := c.Svc.GetWorkspaceManifest(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceManifestResponse(manifest))
}

func (c *SessionsController) getWorkspaceHistory(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/history")
		return
	}
	view, err := workspaceViewQuery(r.URL.Query())
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	history, err := c.Svc.GetWorkspaceHistory(r.Context(), sessionID(r), view)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceHistoryResponse(history))
}

func (c *SessionsController) getWorkspaceCommitSelection(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/workspace/history/selection")
		return
	}
	var in WorkspaceCommitSelectionRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	view := workspaceView(in.Branch, in.PRNumber, in.SourceURL, in.ExpectedTipSHA, in.ExpectedBaseSHA)
	selection, err := c.Svc.GetWorkspaceCommitSelection(r.Context(), sessionID(r), view, in.CommitSHAs, strings.TrimSpace(in.WorkspaceVersion))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceCommitSelectionResponse(selection))
}

func (c *SessionsController) listWorkspaceBranches(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/branches")
		return
	}
	branches, err := c.Svc.ListWorkspaceBranches(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceBranchesResponse(branches))
}

// workspaceView builds the view a JSON body selects. The service validates it.
func workspaceView(branch string, prNumber int, sourceURL, expectedTipSHA, expectedBaseSHA string) sessionsvc.WorkspaceView {
	return sessionsvc.WorkspaceView{
		Branch:          strings.TrimSpace(branch),
		PRNumber:        prNumber,
		SourceURL:       strings.TrimSpace(sourceURL),
		ExpectedTipSHA:  strings.TrimSpace(expectedTipSHA),
		ExpectedBaseSHA: strings.TrimSpace(expectedBaseSHA),
	}
}

// workspaceViewQuery parses the branch or pull request a workspace read
// selects. It only parses; the service validates the selection.
func workspaceViewQuery(query url.Values) (sessionsvc.WorkspaceView, error) {
	view := workspaceView(query.Get("branch"), 0, query.Get("sourceUrl"), query.Get("expectedTipSha"), query.Get("expectedBaseSha"))
	if query.Has("branch") && view.Branch == "" {
		return sessionsvc.WorkspaceView{}, apierr.Invalid("INVALID_WORKSPACE_BRANCH", "branch must not be empty", nil)
	}
	if raw := strings.TrimSpace(query.Get("prNumber")); raw != "" {
		number, err := strconv.Atoi(raw)
		if err != nil || number <= 0 {
			return sessionsvc.WorkspaceView{}, apierr.Invalid("INVALID_WORKSPACE_VIEW", "prNumber must be a positive integer", nil)
		}
		view.PRNumber = number
	}
	return view, nil
}

func (c *SessionsController) getWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/file")
		return
	}
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "WORKSPACE_PATH_REQUIRED", "path is required", nil)
		return
	}
	section := sessionsvc.WorkspaceFileSection(strings.TrimSpace(r.URL.Query().Get("section")))
	commitSHA := strings.TrimSpace(r.URL.Query().Get("commitSha"))
	var file sessionsvc.WorkspaceFileDetail
	var err error
	if workspaceSnapshotRequested(r.URL.Query()) {
		input, parseErr := workspaceSnapshotQuery(r.URL.Query())
		if parseErr != nil {
			envelope.WriteError(w, r, parseErr)
			return
		}
		file, err = c.Svc.GetWorkspaceSnapshotFile(r.Context(), sessionID(r), input)
	} else if commitSHA != "" {
		file, err = c.Svc.GetWorkspaceFileAtCommit(r.Context(), sessionID(r), relPath, commitSHA)
	} else {
		file, err = c.Svc.GetWorkspaceFile(r.Context(), sessionID(r), relPath, section)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceFileResponse(file))
}

func (c *SessionsController) updateWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PUT", "/api/v1/sessions/{sessionId}/workspace/file")
		return
	}
	var in UpdateWorkspaceFileRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "WORKSPACE_PATH_REQUIRED", "path is required", nil)
		return
	}
	file, err := c.Svc.UpdateWorkspaceFile(r.Context(), sessionID(r), sessionsvc.UpdateWorkspaceFileInput{
		Path:                    in.Path,
		Content:                 in.Content,
		ExpectedFileFingerprint: strings.TrimSpace(in.ExpectedFileFingerprint),
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceFileResponse(file))
}

func (c *SessionsController) listPRFiles(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/pr/{prNumber}/files")
		return
	}
	number, err := strconv.Atoi(chi.URLParam(r, "prNumber"))
	if err != nil || number <= 0 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_PR_NUMBER", "prNumber must be a positive integer", nil)
		return
	}
	files, err := c.Svc.ListPRFiles(r.Context(), sessionID(r), number, strings.TrimSpace(r.URL.Query().Get("sourceUrl")))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, prFilesResponse(files))
}

func (c *SessionsController) getPRFile(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/pr/{prNumber}/file")
		return
	}
	number, err := strconv.Atoi(chi.URLParam(r, "prNumber"))
	if err != nil || number <= 0 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_PR_NUMBER", "prNumber must be a positive integer", nil)
		return
	}
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "WORKSPACE_PATH_REQUIRED", "path is required", nil)
		return
	}
	query := r.URL.Query()
	var previousPath *string
	if query.Has("previousPath") {
		value := strings.TrimSpace(query.Get("previousPath"))
		previousPath = &value
	}
	var file sessionsvc.WorkspaceFileDetail
	if commitSHA := strings.TrimSpace(query.Get("commitSha")); commitSHA != "" {
		file, err = c.Svc.GetPRFileAtCommit(r.Context(), sessionID(r), number, strings.TrimSpace(query.Get("sourceUrl")), relPath, commitSHA)
	} else {
		file, err = c.Svc.GetPRFile(r.Context(), sessionID(r), number, strings.TrimSpace(query.Get("sourceUrl")), relPath, previousPath)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceFileResponse(file))
}

func (c *SessionsController) getPRFileRevision(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/pr/{prNumber}/file/revision")
		return
	}
	number, err := strconv.Atoi(chi.URLParam(r, "prNumber"))
	if err != nil || number <= 0 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_PR_NUMBER", "prNumber must be a positive integer", nil)
		return
	}
	query := r.URL.Query()
	relPath := strings.TrimSpace(query.Get("path"))
	if relPath == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "WORKSPACE_PATH_REQUIRED", "path is required", nil)
		return
	}
	side := sessionsvc.WorkspaceFileBlobSide(strings.TrimSpace(query.Get("side")))
	if side == "" {
		side = sessionsvc.WorkspaceBlobAfter
	}
	var revision sessionsvc.WorkspaceFileRevision
	if commitSHA := strings.TrimSpace(query.Get("commitSha")); commitSHA != "" {
		revision, err = c.Svc.GetPRFileRevisionAtCommit(r.Context(), sessionID(r), number, strings.TrimSpace(query.Get("sourceUrl")), relPath, side, commitSHA)
	} else {
		revision, err = c.Svc.GetPRFileRevision(r.Context(), sessionID(r), number, strings.TrimSpace(query.Get("sourceUrl")), relPath, side)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	envelope.WriteJSON(w, http.StatusOK, workspaceFileRevisionResponse(revision))
}

func (c *SessionsController) getWorkspaceDiffs(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/workspace/diffs")
		return
	}
	var in WorkspaceDiffRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	diffs, err := c.Svc.GetWorkspaceDiffs(r.Context(), sessionID(r), sessionsvc.WorkspaceDiffInput{
		Scope:            sessionsvc.WorkspaceDiffScope(in.Scope),
		Paths:            in.Paths,
		ContextLines:     in.ContextLines,
		IgnoreWhitespace: in.IgnoreWhitespace,
		WorkspaceVersion: in.WorkspaceVersion,
		CommitSHA:        strings.TrimSpace(in.CommitSHA),
		CommitSHAs:       in.CommitSHAs,
		View:             workspaceView(in.Branch, in.PRNumber, in.SourceURL, in.ExpectedTipSHA, in.ExpectedBaseSHA),
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceDiffsResponse(diffs))
}

func (c *SessionsController) getWorkspaceFileRevision(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/file/revision")
		return
	}
	query := r.URL.Query()
	relPath := strings.TrimSpace(query.Get("path"))
	if relPath == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "WORKSPACE_PATH_REQUIRED", "path is required", nil)
		return
	}
	side := sessionsvc.WorkspaceFileBlobSide(strings.TrimSpace(query.Get("side")))
	if side == "" {
		side = sessionsvc.WorkspaceBlobAfter
	}
	view, err := workspaceViewQuery(query)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	commitSHA := strings.TrimSpace(query.Get("commitSha"))
	var commitSHAs []string
	for _, sha := range strings.Split(query.Get("commitShas"), ",") {
		if sha = strings.TrimSpace(sha); sha != "" {
			commitSHAs = append(commitSHAs, sha)
		}
	}
	scope := sessionsvc.WorkspaceDiffScope(strings.TrimSpace(query.Get("scope")))
	workspaceVersion := strings.TrimSpace(query.Get("workspaceVersion"))
	expectedRevision := strings.TrimSpace(query.Get("expectedRevision"))
	var revision sessionsvc.WorkspaceFileRevision
	// Original bytes require both the selected manifest and detail pins.
	original := query.Has("expectedEntryFingerprint") || query.Has("expectedFileFingerprint")
	if original && (query.Get("expectedEntryFingerprint") == "" || query.Get("expectedFileFingerprint") == "") {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_WORKSPACE_ORIGINAL", "Both file fingerprints are required", nil)
		return
	}
	if original || query.Get("snapshot") == "true" || view.Branch != "" || view.PRNumber != 0 || view.SourceURL != "" || commitSHA != "" || len(commitSHAs) > 0 {
		revision, err = c.Svc.GetWorkspaceSelectionFileRevision(r.Context(), sessionID(r), sessionsvc.WorkspaceSelectionRevisionInput{
			ExpectedEntryFingerprint: query.Get("expectedEntryFingerprint"), ExpectedFileFingerprint: query.Get("expectedFileFingerprint"),
			Snapshot: query.Get("snapshot") == "true", Path: relPath, Side: side, Scope: scope, View: view, CommitSHA: commitSHA, CommitSHAs: commitSHAs, WorkspaceVersion: workspaceVersion, ExpectedRevision: expectedRevision,
		})
	} else {
		revision, err = c.Svc.GetWorkspaceFileRevision(r.Context(), sessionID(r), relPath, scope, side, workspaceVersion, expectedRevision)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	envelope.WriteJSON(w, http.StatusOK, workspaceFileRevisionResponse(revision))
}

func (c *SessionsController) searchWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/search")
		return
	}
	query := r.URL.Query()
	limit := 0
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_WORKSPACE_SEARCH_LIMIT", "limit is invalid", nil)
			return
		}
		limit = parsed
	}
	result, err := c.Svc.SearchWorkspaceFiles(r.Context(), sessionID(r), query.Get("query"), query.Get("cursor"), limit)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceFileSearchResponse(result))
}

func (c *SessionsController) searchWorkspaceContent(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/search/content")
		return
	}
	hits, err := c.Svc.SearchWorkspaceContent(r.Context(), sessionID(r), r.URL.Query().Get("query"))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	resp := WorkspaceContentSearchResponse{Results: make([]WorkspaceContentSearchHitResponse, 0, len(hits))}
	for _, hit := range hits {
		resp.Results = append(resp.Results, WorkspaceContentSearchHitResponse{Path: hit.Path, Line: hit.Line, Text: hit.Text})
	}
	envelope.WriteJSON(w, http.StatusOK, resp)
}

// resolveWorkspacePath classifies a path from chat as a workspace file, a
// session artifact, or neither, so the renderer can open it without knowing
// where the session's worktree lives.
func (c *SessionsController) resolveWorkspacePath(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/resolve")
		return
	}
	result, err := c.Svc.ResolveWorkspacePath(r.Context(), sessionID(r), r.URL.Query().Get("path"))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, WorkspacePathResolutionResponse{
		SessionID: result.SessionID,
		Kind:      result.Kind,
		Path:      result.Path,
	})
}

func (c *SessionsController) linkedWorkspaceFiles(w http.ResponseWriter, r *http.Request) {
	reader, ok := c.Svc.(interface {
		GetLinkedWorkspaceFiles(context.Context, domain.SessionID, string) (sessionsvc.LinkedWorkspaceFiles, error)
	})
	if !ok {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/linked-worktree")
		return
	}
	files, err := reader.GetLinkedWorkspaceFiles(r.Context(), sessionID(r), r.URL.Query().Get("path"))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, LinkedWorkspaceFilesResponse{Branch: files.Branch, Manifest: workspaceManifestResponse(files.Manifest)})
}

// listWorkspaceTree returns one directory level of the session workspace's
// full file tree, git-status decorated. Unlike listWorkspaceFiles (changed
// files only), path is optional: an empty or missing path lists the
// workspace root.
func (c *SessionsController) listWorkspaceTree(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/tree")
		return
	}
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	var tree sessionsvc.WorkspaceTree
	var err error
	if workspaceSnapshotRequested(r.URL.Query()) || r.URL.Query().Has("commitSha") {
		input, parseErr := workspaceSnapshotQuery(r.URL.Query())
		if parseErr != nil {
			envelope.WriteError(w, r, parseErr)
			return
		}
		tree, err = c.Svc.ListWorkspaceSnapshotTree(r.Context(), sessionID(r), input, r.URL.Query().Get("filter"))
	} else {
		tree, err = c.Svc.ListWorkspaceTree(r.Context(), sessionID(r), relPath)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, workspaceTreeResponse(tree))
}

// getWorkspaceFileBlob streams one side of an image file's diff. The renderer
// points an <img> straight at this route, so the response is the raw bytes with
// their media type rather than a JSON envelope.
func (c *SessionsController) getWorkspaceFileBlob(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/file/blob")
		return
	}
	relPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if relPath == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "WORKSPACE_PATH_REQUIRED", "path is required", nil)
		return
	}
	side := sessionsvc.WorkspaceFileBlobSide(strings.TrimSpace(r.URL.Query().Get("side")))
	if side == "" {
		side = sessionsvc.WorkspaceBlobAfter
	}
	var blob sessionsvc.WorkspaceFileBlob
	var err error
	if workspaceSnapshotRequested(r.URL.Query()) || r.URL.Query().Has("commitSha") {
		input, parseErr := workspaceSnapshotQuery(r.URL.Query())
		if parseErr != nil {
			envelope.WriteError(w, r, parseErr)
			return
		}
		input.Side = side
		blob, err = c.Svc.GetWorkspaceSnapshotBlob(r.Context(), sessionID(r), input)
	} else {
		blob, err = c.Svc.GetWorkspaceFileBlob(r.Context(), sessionID(r), relPath, side)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", blob.MediaType)
	h.Set("Content-Length", strconv.Itoa(len(blob.Data)))
	// The worktree changes under the viewer, and the URL carries no content
	// hash, so a cached response would show a stale image after every edit.
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(blob.Data)
}

// branchStateReconciler refreshes a session's persisted branch facts.
type branchStateReconciler interface {
	ReconcileSessionBranchState(ctx context.Context, id domain.SessionID) error
}

func (c *SessionsController) streamWorkspaceChanges(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/workspace/events")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusInternalServerError, "internal", "SSE_UNSUPPORTED", "Streaming is not supported by this server", nil)
		return
	}
	paths, err := c.Svc.WorkspaceWatchPaths(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	changes, err := workspacewatch.Watch(r.Context(), paths...)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	// The watcher cannot report edits made before it existed. Reconcile both
	// workspace caches after the watch is installed and before telling the client
	// it can stop fallback polling.
	if _, err := c.Svc.ReconcileWorkspaceManifest(r.Context(), sessionID(r)); err != nil {
		envelope.WriteError(w, r, err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, "event: ready\ndata: {}\n\n"); err != nil {
		return
	}
	flusher.Flush()

	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case _, ok := <-changes:
			if !ok {
				return
			}
			c.Svc.InvalidateWorkspaceCache(sessionID(r))
			payload := struct {
				Kind             string `json:"kind"`
				WorkspaceVersion string `json:"workspaceVersion,omitempty"`
				Refreshing       bool   `json:"refreshing"`
				Overflow         bool   `json:"overflow"`
			}{Kind: "dirty", Refreshing: true, Overflow: true}
			data, _ := json.Marshal(payload)
			if _, err := fmt.Fprintf(w, "event: workspace_changed\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
			if manifest, refreshErr := c.Svc.RefreshWorkspaceManifest(r.Context(), sessionID(r)); refreshErr == nil {
				payload.Kind = "version"
				payload.WorkspaceVersion = manifest.WorkspaceVersion
				payload.Refreshing = false
				data, _ = json.Marshal(payload)
				if _, err := fmt.Fprintf(w, "event: workspace_changed\ndata: %s\n\n", data); err != nil {
					return
				}
				flusher.Flush()
			}
			// The same watch sees commits and pushes. Branch facts refresh after
			// the file list so a commit never delays it, and their change
			// streams to every client as session_updated.
			if reconciler, ok := c.Svc.(branchStateReconciler); ok {
				_ = reconciler.ReconcileSessionBranchState(r.Context(), sessionID(r))
			}
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, "event: heartbeat\ndata: {}\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (c *SessionsController) listPRs(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/sessions/{sessionId}/pr")
		return
	}
	listing, err := c.Svc.ListPRListing(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	linked := make([]SessionPRReference, len(listing.Linked))
	for i, ref := range listing.Linked {
		linked[i] = SessionPRReference{URL: ref.URL, Provider: ref.Provider, Host: ref.Host, Repo: ref.Repository, Number: ref.Number}
	}
	envelope.WriteJSON(w, http.StatusOK, ListSessionPRsResponse{SessionID: sessionID(r), PRs: sessionPRSummaries(listing.Tracked), LinkedPRs: linked})
}

func (c *SessionsController) claimPR(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/pr/claim")
		return
	}
	var in ClaimPRRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if strings.TrimSpace(in.PR) == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "PR_REQUIRED", "pr is required", nil)
		return
	}
	allowTakeover := true
	if in.AllowTakeover != nil {
		allowTakeover = *in.AllowTakeover
	}
	res, err := c.Svc.ClaimPR(r.Context(), sessionID(r), in.PR, sessionsvc.ClaimPROptions{AllowTakeover: allowTakeover, Review: in.Review, RequestID: in.RequestID, Publish: in.Publish})
	if err != nil {
		writeSessionPRError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ClaimPRResponse{ReviewRequest: res.ReviewRequest, OK: true, SessionID: sessionID(r), PRs: sessionPRFacts(res.PRs), BranchChanged: res.BranchChanged, TakenOverFrom: nonNilSessionIDs(res.TakenOverFrom)})
}

func (c *SessionsController) rename(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PATCH", "/api/v1/sessions/{sessionId}")
		return
	}
	var in RenameSessionRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "DISPLAY_NAME_REQUIRED", "displayName is required", nil)
		return
	}
	if utf8.RuneCountInString(displayName) > maxDisplayNameLen {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "DISPLAY_NAME_TOO_LONG", fmt.Sprintf("displayName must be %d characters or fewer", maxDisplayNameLen), nil)
		return
	}
	if err := c.Svc.Rename(r.Context(), sessionID(r), displayName); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, RenameSessionResponse{OK: true, SessionID: sessionID(r), DisplayName: displayName})
}

func (c *SessionsController) setMergePolicy(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PATCH", "/api/v1/sessions/{sessionId}/merge-policy")
		return
	}
	var in SetSessionMergePolicyRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	sess, err := c.Svc.SetTerminateOnPRMerge(r.Context(), sessionID(r), in.TerminateOnPRMerge)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SetSessionMergePolicyResponse{
		OK:                 true,
		SessionID:          sessionID(r),
		TerminateOnPRMerge: in.TerminateOnPRMerge,
		Session:            sessionView(r, sess),
	})
}

func (c *SessionsController) setAutoInjectReviewPolicy(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PATCH", "/api/v1/sessions/{sessionId}/auto-inject-review")
		return
	}
	var in SetSessionAutoInjectReviewRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	sess, err := c.Svc.SetAutoInjectReview(r.Context(), sessionID(r), in.AutoInjectReview)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SetSessionAutoInjectReviewResponse{
		OK:               true,
		SessionID:        sessionID(r),
		AutoInjectReview: in.AutoInjectReview,
		Session:          sessionView(r, sess),
	})
}

func (c *SessionsController) setAutoInjectCIPolicy(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PATCH", "/api/v1/sessions/{sessionId}/auto-inject-ci")
		return
	}
	// Decode through a pointer so an omitted required field remains distinct
	// from the valid explicit value {"autoInjectCI":false}. The public request
	// DTO stays non-pointer so the generated OpenAPI schema remains a required,
	// non-nullable boolean.
	var in struct {
		AutoInjectCI *bool `json:"autoInjectCI"`
	}
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if in.AutoInjectCI == nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "AUTO_INJECT_CI_REQUIRED", "autoInjectCI is required", nil)
		return
	}
	autoInjectCI := *in.AutoInjectCI
	sess, err := c.Svc.SetAutoInjectCI(r.Context(), sessionID(r), autoInjectCI)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SetSessionAutoInjectCIResponse{
		OK:           true,
		SessionID:    sessionID(r),
		AutoInjectCI: autoInjectCI,
		Session:      sessionView(r, sess),
	})
}

func (c *SessionsController) setReviewer(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PUT", "/api/v1/sessions/{sessionId}/reviewer")
		return
	}
	var in SetSessionReviewerRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	sess, err := c.Svc.SetReviewerHarness(r.Context(), sessionID(r), in.Harness, in.AgentConfig)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, sess)})
}

func (c *SessionsController) setAutoReview(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "PUT", "/api/v1/sessions/{sessionId}/auto-review")
		return
	}
	var in SetSessionAutoReviewRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if !in.enabledPresent {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "AUTO_REVIEW_ENABLED_REQUIRED", "enabled is required", nil)
		return
	}
	sess, err := c.Svc.SetAutoReview(r.Context(), sessionID(r), in.Enabled)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, sess)})
}

func (c *SessionsController) restore(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/restore")
		return
	}
	out, err := c.Svc.Restore(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, RestoreSessionResponse{OK: true, SessionID: sessionID(r), RestoreMode: out.Mode, Session: sessionView(r, out.Session)})
}

func (c *SessionsController) pin(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/pin")
		return
	}
	sess, err := c.Svc.Pin(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, sess)})
}

func (c *SessionsController) unpin(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "DELETE", "/api/v1/sessions/{sessionId}/pin")
		return
	}
	sess, err := c.Svc.Unpin(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, sess)})
}

func reviewedAgent(w http.ResponseWriter, r *http.Request) (*http.Request, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	values, present := query["expectedAgentRevision"]
	if err == nil && !present {
		return r, true
	}
	value := query.Get("expectedAgentRevision")
	if _, decodeErr := hex.DecodeString(value); err != nil || len(values) != 1 || len(value) != 64 || decodeErr != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_AGENT_REVISION", "Expected one agent revision", nil)
		return nil, false
	}
	return r.WithContext(sessionmanager.WithAgentRevision(r.Context(), value)), true
}

func (c *SessionsController) resumeAgent(w http.ResponseWriter, r *http.Request) {
	r, valid := reviewedAgent(w, r)
	if !valid {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/resume-agent")
		return
	}
	var out sessionsvc.ResumeAgentOutcome
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["expectedOpenRevision"]) > 1 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_TASK_REVISION", "Expected one task revision", nil)
		return
	}
	if query.Has("expectedOpenRevision") {
		revision, parseErr := strconv.ParseInt(query.Get("expectedOpenRevision"), 10, 64)
		if parseErr != nil || revision < 0 {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_TASK_REVISION", "Expected a nonnegative task revision", nil)
			return
		}
		guarded, ok := c.Svc.(interface {
			ResumeOpenTask(context.Context, domain.SessionID, int64) (sessionsvc.ResumeAgentOutcome, error)
		})
		if !ok {
			apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/resume-agent")
			return
		}
		out, err = guarded.ResumeOpenTask(r.Context(), sessionID(r), revision)
	} else {
		out, err = c.Svc.ResumeAgent(r.Context(), sessionID(r))
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ResumeAgentResponse{
		OK:         true,
		SessionID:  sessionID(r),
		ResumeMode: out.Mode,
		Session:    sessionView(r, out.Session),
	})
}

func (c *SessionsController) exitAgent(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/exit-agent")
		return
	}
	out, err := c.Svc.ExitAgent(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ExitAgentResponse{
		OK:        true,
		SessionID: sessionID(r),
		Session:   sessionView(r, out.Session),
	})
}

func (c *SessionsController) kill(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/kill")
		return
	}
	var in KillSessionRequest
	if err := decodeJSON(r, &in); err != nil && !errors.Is(err, io.EOF) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	result, err := c.Svc.RequestKill(sessionsvc.WithActionCaller(r.Context(), in.CallerSessionID), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	// The session is already archived here, so a failed delete must not fail
	// the request: the caller would roll back an archive that happened. The
	// response reports it instead and the files stay on disk.
	artifactsDeleted := false
	if in.DeleteArtifacts {
		if err := c.Svc.DeleteArtifacts(r.Context(), sessionID(r)); err != nil {
			slog.WarnContext(r.Context(), "delete session artifacts after archive", "session", sessionID(r), "err", err)
		} else {
			artifactsDeleted = true
		}
	}
	envelope.WriteJSON(w, http.StatusOK, KillSessionResponse{OK: true, SessionID: sessionID(r), Freed: result.Freed, CleanupPending: result.CleanupPending, ArtifactsDeleted: artifactsDeleted})
}

func (c *SessionsController) archiveCompleted(w http.ResponseWriter, r *http.Request) {
	var in ArchiveCompletedSessionRequest
	if err := decodeJSONStrict(r, &in); err != nil || strings.TrimSpace(string(in.ProjectID)) == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_PROJECT", "A project ID is required", nil)
		return
	}
	guarded, ok := c.Svc.(interface {
		RequestArchiveCompleted(context.Context, domain.SessionID, domain.ProjectID) (sessionmanager.KillResult, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "COMPLETED_ARCHIVE_UNSUPPORTED", "This daemon cannot safely archive completed tasks", nil)
		return
	}
	result, err := guarded.RequestArchiveCompleted(r.Context(), sessionID(r), in.ProjectID)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, KillSessionResponse{OK: true, SessionID: sessionID(r), Freed: result.Freed, CleanupPending: result.CleanupPending})
}

// rollback undoes a partially-completed spawn: if the session row is still in
// seed state (no workspace, no runtime handle yet), the row is deleted
// outright. If anything observable has landed it falls back to Kill so the
// runtime/workspace are torn down. Used by `ao spawn --claim-pr` to undo a
// session whose claim step failed, avoiding the orphan terminated row a
// plain Kill would leave behind.
func (c *SessionsController) rollback(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/rollback")
		return
	}
	out, err := c.Svc.RollbackSpawn(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, RollbackSessionResponse{OK: true, SessionID: sessionID(r), Deleted: out.Deleted, Killed: out.Killed})
}

// sessionDeleteService is optional so unrelated controller fakes keep
// implementing the stable SessionService surface.
type sessionDeleteService interface {
	Delete(ctx context.Context, id domain.SessionID, cleanup bool) error
}

// deleteSession permanently removes a terminated session's record. The service
// refuses a live session, and one whose worktree is not cleaned up yet unless
// the caller asks it to clean it up first.
func (c *SessionsController) deleteSession(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(sessionDeleteService)
	if !ok {
		apispec.NotImplemented(w, r, http.MethodDelete, "/api/v1/sessions/{sessionId}")
		return
	}
	if err := svc.Delete(r.Context(), sessionID(r), r.URL.Query().Get("cleanup") == "true"); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, DeleteSessionResponse{OK: true, SessionID: sessionID(r)})
}

func (c *SessionsController) cleanup(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/cleanup")
		return
	}
	out, err := c.Svc.Cleanup(r.Context(), domain.ProjectID(r.URL.Query().Get("project")))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	skipped := make([]CleanupSkippedSession, 0, len(out.Skipped))
	for _, skip := range out.Skipped {
		skipped = append(skipped, CleanupSkippedSession{SessionID: skip.SessionID, Code: string(skip.Code), Reason: skip.Reason})
	}
	envelope.WriteJSON(w, http.StatusOK, CleanupSessionsResponse{
		OK: true, Cleaned: out.Cleaned, AlreadyGone: out.AlreadyGone, Skipped: skipped,
	})
}

func (c *SessionsController) send(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/send")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSendBodyBytes)
	var in SendSessionMessageRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if !validateDirectNotificationPolicy(w, r, in.SenderSessionID, in.NotificationPolicy, false) {
		return
	}
	if err := in.Purpose.Validate(); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_MESSAGE_PURPOSE", err.Error(), nil)
		return
	}
	if in.Message == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "MESSAGE_REQUIRED", "Message is required", nil)
		return
	}
	if len(in.Message) > maxMessageLen {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "MESSAGE_TOO_LONG", "Message is too long", nil)
		return
	}
	var attachment *ports.SpawnAttachment
	if in.Attachment != nil {
		decoded, attachErr := decodeAttachment(*in.Attachment, maxAttachmentBytes)
		if attachErr != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", attachErr.code, attachErr.message, nil)
			return
		}
		attachment = &decoded
	}
	message := domain.SanitizeControlChars(in.Message)
	var err error
	if in.UserAuthored || in.SenderSessionID != "" {
		sender, ok := c.Svc.(sessionMessageOptionsSender)
		if !ok {
			apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/send")
			return
		}
		err = sender.SendWithOptions(r.Context(), sessionID(r), message, attachment, ports.MessageDeliveryOptions{AuthoredByUser: in.UserAuthored, SenderSessionID: in.SenderSessionID, Purpose: in.Purpose})
	} else {
		err = c.Svc.Send(r.Context(), sessionID(r), message, attachment)
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SendSessionMessageResponse{OK: true, SessionID: sessionID(r), Message: message})
}

func (c *SessionsController) delegateTask(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/orchestrators/delegate")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxSpawnBodyBytes)
	var in DelegateTaskRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if (in.WorkflowPublisher != nil || in.WorkflowPanelKey != "") && !allowWorkflowPublisher(w, r) {
		return
	}
	if in.WorkflowReaderKey != "" && in.WorkflowRef == "" && in.TaskType.WithDefault() != domain.TaskImplementation {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_WORKFLOW", "Reader settings require a workflow", nil))
		return
	}
	if err := in.TaskType.ValidateWorkflow(in.WorkflowRef); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_WORKFLOW", err.Error(), nil)
		return
	}
	if err := in.TaskType.ValidateCreation(); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil))
		return
	}
	if err := in.Review.Validate(in.TaskType); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_REVIEW_SETTINGS", err.Error(), nil))
		return
	}
	if err := in.TaskType.ValidateAutomation(false, in.AutoMerge, false, false); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_TASK_WORKFLOW", err.Error(), nil))
		return
	}
	if err := domain.ValidateMaxCost(in.MaxCostUSD); err != nil {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_COST_LIMIT", err.Error(), nil))
		return
	}

	if !validClientRequestID(in.ClientRequestID) {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_CLIENT_REQUEST_ID", "clientRequestId must be 1-128 visible characters", nil)
		return
	}
	if in.ProjectID == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "PROJECT_ID_REQUIRED", "projectId is required", nil)
		return
	}
	if len(in.Brief) > maxPromptLen {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "TASK_TOO_LONG", "Task must be 100 KiB or fewer", nil)
		return
	}
	if utf8.RuneCountInString(strings.TrimSpace(in.Model)) > maxModelLen {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "MODEL_TOO_LONG", "Model must be 256 characters or fewer", nil)
		return
	}
	if in.Mode != "" {
		mode, err := domain.ParseSessionMode(string(in.Mode))
		if err != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_SESSION_MODE", "mode must be chat or tui", nil)
			return
		}
		in.Mode = mode
	}
	if !in.ApprovalMode.Valid() {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_APPROVAL_MODE", "approvalMode is invalid", nil)
		return
	}
	attachments, attachErr := decodeSpawnAttachments(in.Attachments)
	if attachErr != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", attachErr.code, attachErr.message, nil)
		return
	}
	requestHash := ""
	if in.ClientRequestID != "" {
		keyless := in
		keyless.ClientRequestID = ""
		keyless.TaskPreparation = ""
		keyless.Attachments = nil
		requestHash = clientRequestFingerprint("delegate", keyless, attachments)
	}

	out, err := c.Svc.DelegateTask(r.Context(), sessionsvc.DelegateTaskInput{WorkflowReaderKey: in.WorkflowReaderKey, UseMemories: in.UseMemories, Review: in.Review, RequestedOutput: in.RequestedOutput, WorkflowPanelKey: in.WorkflowPanelKey, WorkflowPublisher: in.WorkflowPublisher, WorkflowRef: in.WorkflowRef, TaskType: in.TaskType, AutoMergeEnabled: in.AutoMerge, TaskGroup: in.TaskGroup, MaxCostUSD: in.MaxCostUSD,
		ClientRequestID:   in.ClientRequestID,
		ClientRequestHash: requestHash,
		ProjectID:         in.ProjectID,
		Brief:             domain.SanitizeControlChars(in.Brief),
		BaseBranch:        strings.TrimSpace(in.BaseBranch),
		Branch:            domain.SanitizeControlChars(strings.TrimSpace(in.Branch)),
		RequestedAgent:    in.Agent,
		Model:             domain.SanitizeControlChars(strings.TrimSpace(in.Model)),
		Effort:            sanitizedOptionalString(in.Effort),
		ApprovalMode:      in.ApprovalMode,
		RequestedMode:     in.Mode,
		AccountID:         strings.TrimSpace(in.AccountID),
		Attachments:       attachments,
		TaskPreparation:   domain.TaskPreparationToken(strings.TrimSpace(in.TaskPreparation)),
	})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusAccepted, DelegateTaskResponse{OK: true, WorkerID: out.WorkerID, OrchestratorID: out.OrchestratorID})
}

func validClientRequestID(id string) bool {
	return id == "" || len(id) <= maxIdempotencyKey && strings.TrimSpace(id) == id && strings.IndexFunc(id, unicode.IsControl) < 0
}

func clientRequestFingerprint(route string, request any, attachments []ports.SpawnAttachment) string {
	h := sha256.New()
	_ = json.NewEncoder(h).Encode(struct {
		Route   string
		Request any
	}{route, request})
	for _, attachment := range attachments {
		_, _ = fmt.Fprintf(h, "%d:%s:%d:", len(attachment.Ext), attachment.Ext, len(attachment.Data))
		_, _ = h.Write(attachment.Data)
	}
	return "v1:" + hex.EncodeToString(h.Sum(nil))
}

func (c *SessionsController) prepareTask(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/projects/{id}/tasks/prepare")
		return
	}
	token, err := c.Svc.PrepareTask(r.Context(), projectID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusAccepted, PrepareTaskResponse{OK: true, TaskPreparation: token})
}

func (c *SessionsController) cancelTaskPreparation(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "DELETE", "/api/v1/task-preparations/{token}")
		return
	}
	if err := c.Svc.CancelTaskPreparation(r.Context(), chi.URLParam(r, "token")); err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func sanitizedOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	sanitized := domain.SanitizeControlChars(strings.TrimSpace(*value))
	return &sanitized
}

// activity records an agent activity-state signal reported by an agent hook
// (via `ao hooks <agent> <event>`). It funnels through the single
// lifecycle.Manager so the reaper and hooks never race on the session's
// activity/termination columns.
func (c *SessionsController) activity(w http.ResponseWriter, r *http.Request) {
	if c.Activity == nil && c.Usage == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/sessions/{sessionId}/activity")
		return
	}
	var in SetActivityRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	state := domain.ActivityState(in.State)
	if state != "" {
		switch state {
		case domain.ActivityActive, domain.ActivityIdle, domain.ActivityWaitingInput, domain.ActivityBlocked, domain.ActivityExited:
		default:
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_ACTIVITY_STATE", "Unknown activity state", nil)
			return
		}
	}
	agentSessionID := capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.AgentSessionID)))
	checkpointOrigin := domain.ConversationCheckpointOrigin(strings.TrimSpace(string(in.ConversationCheckpointOrigin)))
	if !checkpointOrigin.Valid() {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_CONVERSATION_CHECKPOINT_ORIGIN", "Conversation checkpoint origin must be human or coordination", nil)
		return
	}
	if state == "" && agentSessionID == "" && in.Usage == nil && in.SubagentID == "" && !in.PRMayHaveChanged {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "ACTIVITY_OR_SESSION_ID_REQUIRED", "Activity state, agent session ID, or subagent ID is required", nil)
		return
	}
	// The correlation fields ride the same lenient decode: absent on old CLIs.
	// They are externally-supplied strings headed for logs and in-memory maps,
	// so sanitize control chars and cap their length (a truncated id could
	// never match its pre/post counterpart, so overlong values are dropped by
	// the CLI; the cap here is defense against non-AO callers).
	sig := ports.ActivitySignal{
		Timestamp:                    in.ObservedAt,
		Valid:                        state != "",
		State:                        state,
		Event:                        capActivityMeta(domain.SanitizeControlChars(in.Event)),
		ToolName:                     capActivityMeta(domain.SanitizeControlChars(in.ToolName)),
		ToolUseID:                    capActivityMeta(domain.SanitizeControlChars(in.ToolUseID)),
		SubagentID:                   capActivityMeta(domain.SanitizeControlChars(in.SubagentID)),
		AgentSessionID:               agentSessionID,
		LatestUserPrompt:             capActivityText(domain.SanitizeControlChars(strings.TrimSpace(in.LatestUserPrompt)), 16<<10),
		LatestAssistantUpdate:        capActivityText(domain.SanitizeControlChars(strings.TrimSpace(in.LatestAssistantUpdate)), 16<<10),
		FinalAssistantMessage:        capActivityText(domain.SanitizeControlChars(strings.TrimSpace(in.FinalAssistantMessage)), 16<<10),
		TurnUserRequest:              capActivityText(domain.SanitizeControlChars(strings.TrimSpace(in.TurnUserRequest)), 16<<10),
		ExpectedHarness:              domain.AgentHarness(capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.Harness)))),
		ConversationCheckpointOrigin: checkpointOrigin,
		CoordinationID:               capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.CoordinationID))),
		CoordinationProtocol:         in.CoordinationProtocol,
		ProviderTurnID:               capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.ProviderTurnID))),
		SubmissionID:                 capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.SubmissionID))),
		TranscriptPath:               capActivityText(domain.SanitizeControlChars(strings.TrimSpace(in.TranscriptPath)), 4096),
		LaunchID:                     capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.LaunchID))),
		NativeEntrypoint:             capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.Entrypoint))),
		ProcessID:                    max(in.ProcessID, 0),
	}
	if in.RunningSubagentIDs != nil && len(*in.RunningSubagentIDs) <= 128 {
		running := make([]string, 0, len(*in.RunningSubagentIDs))
		for _, id := range *in.RunningSubagentIDs {
			clean := capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(id)))
			if clean == "" {
				running = nil
				break
			}
			running = append(running, clean)
		}
		if running != nil {
			sig.RunningSubagentIDs = &running
		}
	}
	var activityErr error
	if c.Activity != nil && (sig.Valid || sig.AgentSessionID != "" || sig.SubagentID != "") {
		activityErr = c.Activity.ApplyActivitySignal(r.Context(), sessionID(r), sig)
		if err := activityErr; err != nil && !errors.Is(err, ports.ErrActivityProjectionContention) {
			if errors.Is(err, ports.ErrSessionNotFound) {
				envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "SESSION_NOT_FOUND", "Unknown session", nil)
				return
			}
			envelope.WriteError(w, r, err)
			return
		}
	}
	if c.Usage != nil {
		usageSignal := usagesvc.HookSignal{
			Event:           sig.Event,
			LaunchID:        sig.LaunchID,
			NativeSessionID: agentSessionID,
		}
		if in.Usage != nil {
			usageSignal.Harness = domain.AgentHarness(capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(string(in.Usage.Harness)))))
			usageSignal.ProviderHint = capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.Usage.ProviderID)))
			usageSignal.TranscriptPath = capUsagePath(domain.SanitizeControlChars(strings.TrimSpace(in.Usage.TranscriptPath)))
			usageSignal.ModelID = capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.Usage.ModelID)))
			usageSignal.SubagentID = capActivityMeta(domain.SanitizeControlChars(strings.TrimSpace(in.Usage.SubagentID)))
			usageSignal.SubagentTranscriptPath = capUsagePath(domain.SanitizeControlChars(strings.TrimSpace(in.Usage.SubagentTranscriptPath)))
		}
		if err := c.Usage.RecordHook(r.Context(), sessionID(r), usageSignal); err != nil {
			if errors.Is(err, usagesvc.ErrUsageSessionNotFound) {
				envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "SESSION_NOT_FOUND", "Unknown session", nil)
				return
			}
			slog.Default().Warn(
				"usage hook processing failed",
				"session", sessionID(r),
				"event", sig.Event,
				"err", err,
			)
		}
	}
	if activityErr != nil {
		// The projection never committed, so the hook can retry the same payload.
		// Usage observation is independent and must still run on contention.
		w.Header().Set("Retry-After", "1")
		envelope.WriteAPIError(w, r, http.StatusServiceUnavailable, "unavailable", "ACTIVITY_PROJECTION_BUSY", "Concurrent session updates prevented this activity signal from committing; retry the hook", nil)
		return
	}
	if in.PRMayHaveChanged && c.PRRefresh != nil {
		c.PRRefresh.RequestSessionRefresh(sessionID(r))
	}
	envelope.WriteJSON(w, http.StatusOK, SetActivityResponse{OK: true, SessionID: sessionID(r), State: in.State})
}

// capActivityMeta bounds an optional activity correlation string; overlong
// values are dropped, not truncated (see the comment at its call site).
func capActivityMeta(v string) string {
	const maxLen = 256
	if len(v) > maxLen {
		return ""
	}
	return v
}

func capUsagePath(v string) string {
	const maxLen = 4096
	if len(v) > maxLen {
		return ""
	}
	return v
}

func capActivityText(v string, maxLen int) string {
	if maxLen <= 0 || len(v) <= maxLen {
		return v
	}
	const marker = "\n[... truncated by AO ...]\n"
	budget := maxLen - len(marker)
	if budget <= 0 {
		return ""
	}
	head := budget / 2
	tail := budget - head
	return strings.ToValidUTF8(string([]byte(v)[:head])+marker+string([]byte(v)[len(v)-tail:]), "?")
}

func (c *SessionsController) spawnOrchestrator(w http.ResponseWriter, r *http.Request) {
	r, valid := reviewedAgent(w, r)
	if !valid {
		return
	}
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "POST", "/api/v1/orchestrators")
		return
	}
	var in SpawnOrchestratorRequest
	if err := decodeJSON(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid JSON body", nil)
		return
	}
	if in.ProjectID == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "PROJECT_ID_REQUIRED", "projectId is required", nil)
		return
	}
	if in.Mode != "" {
		if _, err := domain.ParseSessionMode(string(in.Mode)); err != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "SESSION_MODE_INVALID", err.Error(), nil)
			return
		}
	}
	if !in.ApprovalMode.Valid() {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_APPROVAL_MODE", "approvalMode is invalid", nil)
		return
	}
	sess, err := c.Svc.SpawnOrchestrator(r.Context(), in.ProjectID, in.Clean, in.Mode, in.ApprovalMode)
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "ORCHESTRATOR_SPAWN_FAILED", "Unable to start orchestrator")
		return
	}
	envelope.WriteJSON(w, http.StatusCreated, SpawnOrchestratorResponse{
		Orchestrator: OrchestratorResponse{ID: sess.ID, ProjectID: sess.ProjectID},
	})
}

func (c *SessionsController) listOrchestrators(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/orchestrators")
		return
	}
	sessions, err := c.Svc.List(r.Context(), sessionsvc.ListFilter{OrchestratorOnly: true})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ListSessionsResponse{Sessions: sessionViews(r, sessions, false)})
}

func (c *SessionsController) getOrchestrator(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, "GET", "/api/v1/orchestrators/{id}")
		return
	}
	sess, err := c.Svc.Get(r.Context(), orchestratorID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	if sess.Kind != domain.KindOrchestrator {
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "SESSION_NOT_FOUND", "Unknown session", nil)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionResponse{Session: sessionView(r, sess)})
}

func sessionID(r *http.Request) domain.SessionID {
	return domain.SessionID(chi.URLParam(r, "sessionId"))
}

func orchestratorID(r *http.Request) domain.SessionID {
	return domain.SessionID(chi.URLParam(r, "id"))
}

func parseSessionListFilter(r *http.Request) (sessionsvc.ListFilter, error) {
	q := r.URL.Query()
	filter := sessionsvc.ListFilter{ProjectID: domain.ProjectID(q.Get("project"))}
	if raw := q.Get("active"); raw != "" {
		active, err := strconv.ParseBool(raw)
		if err != nil {
			return sessionsvc.ListFilter{}, errors.New("active must be a boolean")
		}
		filter.Active = &active
	}
	if raw := q.Get("orchestratorOnly"); raw != "" {
		orchestratorOnly, err := strconv.ParseBool(raw)
		if err != nil {
			return sessionsvc.ListFilter{}, errors.New("orchestratorOnly must be a boolean")
		}
		filter.OrchestratorOnly = orchestratorOnly
	}
	if raw := q.Get("fresh"); raw != "" {
		fresh, err := strconv.ParseBool(raw)
		if err != nil {
			return sessionsvc.ListFilter{}, errors.New("fresh must be a boolean")
		}
		filter.Fresh = fresh
	}
	switch kind := domain.SessionKind(q.Get("kind")); kind {
	case "":
	case domain.KindWorker, domain.KindOrchestrator:
		filter.Kind = kind
	default:
		return sessionsvc.ListFilter{}, errors.New("kind must be worker or orchestrator")
	}
	for key, target := range map[string]*bool{"compact": &filter.Compact, "standaloneChat": &filter.StandaloneChat} {
		if q.Has(key) {
			value, err := strconv.ParseBool(q.Get(key))
			if err != nil || len(q[key]) != 1 {
				return sessionsvc.ListFilter{}, fmt.Errorf("%s must be a boolean", key)
			}
			*target = value
		}
	}
	if filter.StandaloneChat && (filter.ProjectID != "" || filter.OrchestratorOnly || filter.Kind == domain.KindOrchestrator) {
		return sessionsvc.ListFilter{}, errors.New("standaloneChat requires projectless workers")
	}
	if raw := q.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > sessionsvc.MaxListLimit {
			return sessionsvc.ListFilter{}, fmt.Errorf("limit must be an integer from 1 to %d", sessionsvc.MaxListLimit)
		}
		filter.Limit = limit
	}
	if filter.Cursor = q.Get("cursor"); filter.Cursor != "" && filter.Limit == 0 {
		return sessionsvc.ListFilter{}, errors.New("cursor requires limit")
	}
	if q.Has("sort") {
		if len(q["sort"]) != 1 || q.Get("sort") != "tasks" || !filter.SupportsTaskOrder() {
			return sessionsvc.ListFilter{}, errors.New("sort must be tasks for a current project worker page")
		}
		filter.TaskOrder = true
	}
	return filter, nil
}

func isReviewTargetError(err error) bool {
	for _, target := range []error{domain.ErrTaskTypeIneligible, domain.ErrTaskRequestConflict, domain.ErrTaskUnsettled, domain.ErrTaskExecutionClosed, domain.ErrTaskOperationActive, domain.ErrTaskCostLimitReached, sessionsvc.ErrInvalidPRRef, sessionsvc.ErrPRNotFound, sessionsvc.ErrPRNotOpen, sessionsvc.ErrProjectMismatch, sessionsvc.ErrSCMUnavailable} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

func writeSessionPRError(w http.ResponseWriter, r *http.Request, err error) {
	var claimed ports.PRClaimedByActiveSessionError
	switch {
	case errors.Is(err, domain.ErrTaskRequestConflict):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "REVIEW_REQUEST_CONFLICT", "Review request ID or target conflicts with saved work", nil)
	case errors.Is(err, domain.ErrTaskUnsettled), errors.Is(err, domain.ErrTaskExecutionClosed), errors.Is(err, domain.ErrTaskOperationActive), errors.Is(err, domain.ErrTaskCostLimitReached):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "REVIEW_TASK_HELD", err.Error(), nil)

	case errors.Is(err, sessionsvc.ErrInvalidPRRef):
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_PR_REF", "PR reference must be a full PR/MR URL or a number resolved against the project origin or canonical repository. For a workspace child repository, pass its full PR/MR URL; a root without a remote cannot resolve numbers.", nil)
	case errors.Is(err, sessionsvc.ErrPRNotFound):
		envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "PR_NOT_FOUND", "Unknown PR", nil)
	case errors.Is(err, sessionsvc.ErrPRNotOpen):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "PR_NOT_OPEN", "PR is not open", nil)
	case errors.Is(err, ports.ErrPRIdentityConflict):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "PR_IDENTITY_CONFLICT", "This URL is already tracked with a different PR ID. Takeover cannot replace it.", nil)
	case errors.As(err, &claimed):
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "PR_CLAIMED_BY_ACTIVE_SESSION", "PR is already claimed by active session "+string(claimed.Owner)+" (omit --no-takeover to steal)", map[string]any{"ownerSessionId": string(claimed.Owner)})
	case errors.Is(err, sessionsvc.ErrSessionNotClaimable):
		envelope.WriteAPIError(w, r, http.StatusUnprocessableEntity, "unprocessable", "SESSION_NOT_CLAIMABLE", "Session cannot claim PRs", nil)
	case errors.Is(err, sessionsvc.ErrSessionNoWorkspace):
		envelope.WriteAPIError(w, r, http.StatusUnprocessableEntity, "unprocessable", "SESSION_NO_WORKSPACE", "Session has no workspace", nil)
	case errors.Is(err, sessionsvc.ErrProjectMismatch):
		envelope.WriteAPIError(w, r, http.StatusUnprocessableEntity, "unprocessable", "PR_PROJECT_MISMATCH", "PR repository must match the project origin, its explicit canonicalRepoURL, or a registered workspace child origin. For workspace projects, check the registered repositories with ao project get <project-id> --json and pass the child's full PR/MR URL. canonicalRepoURL requires a valid root origin and is not a child-repository allowlist. For single-repo forks, configure the upstream HTTPS repository URL with ao project set-config <project-id> --canonical-repo-url <url> (replaces config; preserve existing fields with --config-json). Git remotes alone do not grant trust.", nil)
	case errors.Is(err, sessionsvc.ErrSCMUnavailable):
		envelope.WriteAPIError(w, r, http.StatusServiceUnavailable, "unavailable", "SCM_UNAVAILABLE", "SCM unavailable", nil)
	default:
		envelope.WriteError(w, r, err)
	}
}

func sessionView(r *http.Request, s domain.Session) SessionView {
	s.TaskType = s.TaskType.WithDefault()
	terminalGeneration := s.Metadata.RuntimeLaunchID
	view := SessionView{
		InteractionState:     s.InteractionState,
		QueueOwned:           s.WorkQueueOwned,
		HasActiveTaskAgent:   s.HasActiveTaskAgent,
		QueueRequestResolved: s.QueueRequestResolved,
		QueueBlockerID:       s.QueueBlockerID,
		ForkSourceSessionID:  s.ForkSourceSessionID,
		TaskEligibility:      s.TaskType.Eligibility(),
		Session:              s,
		TaskLifecycle:        s.TaskLifecycle,
		TaskOperationID:      s.TaskOperationID,
		Branch:               s.Metadata.Branch,
		TerminalGeneration:   terminalGeneration,
		AgentRevision:        sessionmanager.AgentRevision(s.SessionRecord),
		Model:                s.Metadata.Model,
		LastUserMessageAt: func() *time.Time {
			if s.Metadata.LatestUserPromptAt.IsZero() {
				return nil
			}
			at := s.Metadata.LatestUserPromptAt
			return &at
		}(),
		LastInteractionAt: func() *time.Time {
			at := s.Metadata.LatestUserPromptAt
			if s.Metadata.LatestInteractionAt.After(at) {
				at = s.Metadata.LatestInteractionAt
			}
			if at.IsZero() {
				return nil
			}
			return &at
		}(),
		LastEventAt:   s.LastEventAt(),
		PRs:           sessionPRFacts(s.PRs),
		ArtifactFiles: sessionArtifactFiles(r, s),
	}
	return view
}

func sessionViews(r *http.Request, sessions []domain.Session, compact bool) []SessionView {
	out := make([]SessionView, 0, len(sessions))
	for _, s := range sessions {
		if compact {
			s.ArtifactFiles = nil
			s.ProvisionSteps = nil
			s.ProvisionError = ""
			s.BranchState = nil
		}
		out = append(out, sessionView(r, s))
	}
	return out
}

func sessionArtifactFiles(r *http.Request, s domain.Session) []SessionArtifactView {
	out := make([]SessionArtifactView, 0, len(s.ArtifactFiles))
	for _, artifact := range s.ArtifactFiles {
		view := SessionArtifactView{
			SHA256:        artifact.SHA256,
			ID:            artifact.ID,
			Path:          artifact.Path,
			Name:          artifact.Name,
			Kind:          artifact.Kind,
			Size:          artifact.Size,
			UpdatedAt:     artifact.UpdatedAt,
			Registered:    artifact.Registered,
			PreviousPaths: artifact.PreviousPaths,
		}
		if rawURL, ok := artifactRawURL(r, s.ID, artifact.Path); ok {
			view.RawURL = rawURL
		}
		if artifact.Kind == domain.SessionArtifactHTML {
			view.PreviewURL, _ = previewutil.ArtifactFileURL("http://"+r.Host, s.ID, artifact.Path)
			view.InlineURL, _ = previewutil.InlineArtifactFileURL("http://"+r.Host, s.ID, artifact.Path)
		}
		out = append(out, view)
	}
	return out
}

// artifactRawURL builds the raw-bytes fetch URL for one artifact file on the
// artifact preview origin, with ?raw=true so a markdown artifact returns its
// source text rather than server-rendered HTML (matching the ?raw=true
// behavior serveOpenedPreviewFile already applies on every preview route).
func artifactRawURL(r *http.Request, id domain.SessionID, filePath string) (string, bool) {
	raw, err := previewutil.ArtifactFileURL("http://"+r.Host, id, filePath)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	q := u.Query()
	q.Set("raw", "true")
	u.RawQuery = q.Encode()
	return u.String(), true
}

func sessionPRFacts(prs []domain.PRFacts) []SessionPRFacts {
	out := make([]SessionPRFacts, 0, len(prs))
	for _, pr := range prs {
		out = append(out, SessionPRFacts{URL: pr.URL, Number: pr.Number, State: prState(pr), CI: pr.CI, Review: pr.Review, Mergeability: pr.Mergeability, ReviewComments: pr.ReviewComments, UpdatedAt: pr.UpdatedAt})
	}
	return out
}

func sessionPRSummaries(prs []sessionsvc.PRSummary) []SessionPRSummary {
	out := make([]SessionPRSummary, 0, len(prs))
	for _, pr := range prs {
		out = append(out, NewSessionPRSummary(pr))
	}
	return out
}

func workspaceFilesResponse(files sessionsvc.WorkspaceFiles) ListWorkspaceFilesResponse {
	return ListWorkspaceFilesResponse{
		SessionID:        files.SessionID,
		WorkspaceVersion: files.WorkspaceVersion,
		CompareBaseSHA:   files.CompareBaseSHA,
		CompareBaseRef:   files.CompareBaseRef,
		CompareMode:      files.CompareMode,
		Files:            workspaceFileSummariesResponse(files.Files),
		Truncated:        files.Truncated,
		Sections:         workspaceFileSectionsResponse(files.Sections),
		Commits:          workspaceCommitsResponse(files.Commits),
		CommitsTruncated: files.CommitsTruncated,
		Summary:          WorkspaceSummary(files.Summary),
		Degraded:         files.Degraded,
		DegradedCode:     files.DegradedCode,
		Ahead:            files.Ahead,
		Behind:           files.Behind,
	}
}

func workspaceManifestResponse(manifest sessionsvc.WorkspaceManifest) WorkspaceManifestResponse {
	return WorkspaceManifestResponse{
		SessionID:        manifest.SessionID,
		WorkspaceVersion: manifest.WorkspaceVersion,
		CompareBaseSHA:   manifest.CompareBaseSHA,
		CompareBaseRef:   manifest.CompareBaseRef,
		CompareMode:      manifest.CompareMode,
		Files:            workspaceFileSummariesResponse(manifest.Files),
		Sections:         workspaceFileSectionsResponse(manifest.Sections),
		Summary:          WorkspaceSummary(manifest.Summary),
		Truncated:        manifest.Truncated,
		Stale:            manifest.Stale,
		Refreshing:       manifest.Refreshing,
		Degraded:         manifest.Degraded,
		DegradedCode:     manifest.DegradedCode,
	}
}

func workspaceHistoryResponse(history sessionsvc.WorkspaceHistory) WorkspaceHistoryResponse {
	var rangeSummary *WorkspaceSummary
	if history.RangeSummary != nil {
		summary := WorkspaceSummary(*history.RangeSummary)
		rangeSummary = &summary
	}
	return WorkspaceHistoryResponse{
		SessionID: history.SessionID, View: WorkspaceViewResponse(history.View), Commits: workspaceCommitsResponse(history.Commits),
		CommitsTruncated: history.CommitsTruncated, RangeSummary: rangeSummary, Ahead: history.Ahead, Behind: history.Behind,
	}
}

func workspaceBranchesResponse(branches sessionsvc.WorkspaceBranches) WorkspaceBranchesResponse {
	rows := make([]WorkspaceBranchResponse, 0, len(branches.Branches))
	for _, branch := range branches.Branches {
		rows = append(rows, WorkspaceBranchResponse{
			Kind: branch.Kind, Name: branch.Name, TipSHA: branch.TipSHA, UpdatedAt: optionalTime(branch.UpdatedAt),
			CheckedOut: branch.CheckedOut, Detached: branch.Detached, IsDefault: branch.IsDefault,
			PRNumber: branch.PRNumber, PRURL: branch.PRURL, PRTitle: branch.PRTitle,
		})
	}
	return WorkspaceBranchesResponse{
		SessionID: branches.SessionID, Supported: branches.Supported, DefaultBranch: branches.DefaultBranch, Branches: rows, Truncated: branches.Truncated,
	}
}

func prFilesResponse(files sessionsvc.PRFiles) ListPRFilesResponse {
	return ListPRFilesResponse{
		SessionID:        files.SessionID,
		Files:            workspaceFileSummariesResponse(files.Files),
		Commits:          workspaceCommitsResponse(files.Commits),
		CommitsTruncated: files.CommitsTruncated,
		Truncated:        files.Truncated,
		Summary:          WorkspaceSummary(files.Summary),
	}
}

func workspaceFileSummaryResponse(file sessionsvc.WorkspaceFileSummary) WorkspaceFileSummary {
	return WorkspaceFileSummary{
		Path:            file.Path,
		PreviousPath:    file.PreviousPath,
		Status:          file.Status,
		Additions:       file.Additions,
		Deletions:       file.Deletions,
		Size:            file.Size,
		Binary:          file.Binary,
		Editable:        file.Editable,
		FileFingerprint: file.FileFingerprint,
	}
}

func workspaceFileSummariesResponse(files []sessionsvc.WorkspaceFileSummary) []WorkspaceFileSummary {
	out := make([]WorkspaceFileSummary, 0, len(files))
	for _, file := range files {
		out = append(out, workspaceFileSummaryResponse(file))
	}
	return out
}

func workspaceFileSectionsResponse(sections sessionsvc.WorkspaceFileSections) WorkspaceFileSections {
	return WorkspaceFileSections{
		Uncommitted: workspaceFileSummariesResponse(sections.Uncommitted),
		Staged:      workspaceFileSummariesResponse(sections.Staged),
		Unstaged:    workspaceFileSummariesResponse(sections.Unstaged),
		Untracked:   workspaceFileSummariesResponse(sections.Untracked),
		Committed:   workspaceFileSummariesResponse(sections.Committed),
	}
}

func workspaceCommitsResponse(commits []sessionsvc.CommitSummary) []WorkspaceCommitSummary {
	out := make([]WorkspaceCommitSummary, 0, len(commits))
	for _, commit := range commits {
		out = append(out, WorkspaceCommitSummary{
			SHA:       commit.SHA,
			Subject:   commit.Subject,
			Author:    commit.Author,
			Timestamp: commit.Timestamp,
			Files:     workspaceFileSummariesResponse(commit.Files),
		})
	}
	return out
}

func workspaceFileResponse(file sessionsvc.WorkspaceFileDetail) WorkspaceFileResponse {
	return WorkspaceFileResponse{Historical: file.Historical,
		SessionID:        file.SessionID,
		Path:             file.Path,
		PreviousPath:     file.PreviousPath,
		Status:           file.Status,
		Additions:        file.Additions,
		Deletions:        file.Deletions,
		Size:             file.Size,
		Binary:           file.Binary,
		Deleted:          file.Deleted,
		Editable:         file.Editable,
		ImageMediaType:   file.ImageMediaType,
		Content:          file.Content,
		ContentTruncated: file.ContentTruncated,
		Diff:             file.Diff,
		DiffTruncated:    file.DiffTruncated,
		CompareBaseSHA:   file.CompareBaseSHA,
		CompareBaseRef:   file.CompareBaseRef,
		CompareMode:      file.CompareMode,
		WorkspaceVersion: file.WorkspaceVersion,
		FileFingerprint:  file.FileFingerprint,
	}
}

func workspaceCommitSelectionResponse(selection sessionsvc.WorkspaceCommitSelection) WorkspaceCommitSelectionResponse {
	response := WorkspaceCommitSelectionResponse{
		SessionID:  selection.SessionID,
		TipSHA:     selection.View.TipSHA,
		BaseSHA:    selection.View.BaseSHA,
		Contiguous: selection.Contiguous,
		Combinable: selection.Combinable,
		Files:      workspaceFileSummariesResponse(selection.Files),
		Summary:    WorkspaceSummary(selection.Summary),
		Truncated:  selection.Truncated,
	}
	if conflict := selection.Conflict; conflict != nil {
		paths := append([]string{}, conflict.Paths...)
		response.Conflict = &WorkspaceCommitConflictResponse{CommitSHA: conflict.CommitSHA, Paths: paths, Reason: conflict.Reason}
	}
	return response
}

func workspaceDiffsResponse(diffs sessionsvc.WorkspaceDiffs) WorkspaceDiffsResponse {
	groups := make([]WorkspaceDiffGroupResponse, 0, len(diffs.Groups))
	for _, group := range diffs.Groups {
		deferred := make([]WorkspaceDiffDeferredResponse, 0, len(group.Deferred))
		for _, item := range group.Deferred {
			deferred = append(deferred, WorkspaceDiffDeferredResponse{Path: item.Path, Reason: item.Reason})
		}
		groupErrors := make([]WorkspaceDiffErrorResponse, 0, len(group.Errors))
		for _, item := range group.Errors {
			groupErrors = append(groupErrors, WorkspaceDiffErrorResponse{Code: item.Code, Message: item.Message})
		}
		groups = append(groups, WorkspaceDiffGroupResponse{Repository: group.Repository, Patch: group.Patch, Truncated: group.Truncated, IncludedPaths: group.IncludedPaths, Deferred: deferred, Errors: groupErrors})
	}
	return WorkspaceDiffsResponse{SessionID: diffs.SessionID, WorkspaceVersion: diffs.WorkspaceVersion, Groups: groups}
}

func workspaceFileRevisionResponse(revision sessionsvc.WorkspaceFileRevision) WorkspaceFileRevisionResponse {
	return WorkspaceFileRevisionResponse{
		OriginalPath: revision.OriginalPath, FileFingerprint: revision.FileFingerprint,
		SessionID: revision.SessionID, Path: revision.Path, Side: revision.Side, Revision: revision.Revision,
		WorkspaceVersion: revision.WorkspaceVersion, MediaType: revision.MediaType, Encoding: revision.Encoding,
		Size: revision.Size, Exists: revision.Exists, Binary: revision.Binary, Truncated: revision.Truncated, Content: revision.Content,
	}
}

func workspaceFileSearchResponse(result sessionsvc.WorkspaceFileSearch) WorkspaceFileSearchResponse {
	items := make([]WorkspaceFileSearchResultResponse, 0, len(result.Results))
	for _, item := range result.Results {
		items = append(items, WorkspaceFileSearchResultResponse{Path: item.Path, Status: item.Status, Size: item.Size, Binary: item.Binary, FileFingerprint: item.FileFingerprint})
	}
	return WorkspaceFileSearchResponse{SessionID: result.SessionID, Query: result.Query, Results: items, NextCursor: result.NextCursor, Truncated: result.Truncated}
}

func workspaceTreeResponse(tree sessionsvc.WorkspaceTree) ListWorkspaceTreeResponse {
	out := make([]WorkspaceTreeEntry, 0, len(tree.Entries))
	for _, entry := range tree.Entries {
		out = append(out, WorkspaceTreeEntry{
			Name:       entry.Name,
			Path:       entry.Path,
			Type:       entry.Type,
			Status:     entry.Status,
			HasChanges: entry.HasChanges,
			Size:       entry.Size,
			Binary:     entry.Binary,
		})
	}
	return ListWorkspaceTreeResponse{Snapshot: tree.Snapshot,
		SessionID: tree.SessionID,
		Path:      tree.Path,
		Entries:   out,
		Truncated: tree.Truncated,
	}
}

func prState(pr domain.PRFacts) string {
	switch {
	case pr.Merged:
		return string(domain.PRStateMerged)
	case pr.Closed:
		return string(domain.PRStateClosed)
	case pr.Draft:
		return string(domain.PRStateDraft)
	default:
		return string(domain.PRStateOpen)
	}
}

func nonNilSessionIDs(ids []domain.SessionID) []domain.SessionID {
	if ids == nil {
		return []domain.SessionID{}
	}
	return ids
}

// workspaceSnapshotQuery shares the review's source and selection validation.
func workspaceSnapshotQuery(query url.Values) (sessionsvc.WorkspaceSelectionRevisionInput, error) {
	view, err := workspaceViewQuery(query)
	if err != nil {
		return sessionsvc.WorkspaceSelectionRevisionInput{}, err
	}
	return sessionsvc.WorkspaceSelectionRevisionInput{Path: query.Get("path"), View: view, CommitSHA: query.Get("commitSha"), CommitSHAs: strings.FieldsFunc(query.Get("commitShas"), func(r rune) bool { return r == ',' })}, nil
}

// Source selectors must never be silently answered with mutable worktree data.
func workspaceSnapshotRequested(query url.Values) bool {
	return query.Get("snapshot") == "true" || query.Has("branch") || query.Has("prNumber") || query.Has("sourceUrl") || query.Has("expectedTipSha") || query.Has("expectedBaseSha") || query.Has("commitShas")
}

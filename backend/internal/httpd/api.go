package httpd

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/cdc"
	"github.com/aoagents/agent-orchestrator/backend/internal/clienttz"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/daemonupdate"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/memories"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	projectsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
	workflowsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// APIDeps bundles every service the API layer's controllers depend on.
type APIDeps struct {
	Workflows    *workflowsvc.Coordinator
	DispatchGate *dispatch.Gate
	DaemonUpdate *daemonupdate.Service
	HeapProfiles controllers.HeapProfileService
	// SessionForks serves the experimental fork routes. Nil refuses them.
	SessionForks       controllers.SessionForkService
	Awake              controllers.AwakeService
	Agents             controllers.AgentCatalog
	CodexAccounts      controllers.CodexAccountService
	AgentAccounts      controllers.AgentAccountService
	Projects           projectsvc.Manager
	Sessions           controllers.SessionService
	SessionInsights    controllers.SessionInsightsService
	TaskAutoMerge      controllers.TaskAutoMergeStore
	TaskGroups         controllers.TaskGroupStore
	TaskBudgets        *taskbudget.Service
	ArtifactVersions   controllers.ArtifactVersionService
	Automations        controllers.AutomationService
	DesktopWorkspaces  controllers.DesktopWorkspaceService
	Activity           controllers.ActivityRecorder
	PRRefresh          controllers.PRRefresher
	UsageHooks         controllers.UsageHookRecorder
	UsageSummary       controllers.UsageSummaryService
	UsageReport        controllers.UsageReportService
	UsageLimitHistory  controllers.UsageLimitHistoryService
	UsageLimitSetting  controllers.UsageLimitHistorySetting
	SessionMemory      controllers.SessionMemoryService
	SessionSteps       controllers.SessionStepsReader
	PRs                prsvc.ActionManager
	Reviews            reviewsvc.Manager
	Notifications      controllers.NotificationService
	Reports            controllers.ReportService
	WorkQueue          controllers.WorkQueueService
	Coordination       controllers.CoordinationService
	NotificationStream controllers.NotificationStream
	Import             controllers.ImportService
	SessionImport      controllers.SessionImportService
	Directories        controllers.DirectoryBrowserService
	ShellTerminals     controllers.ShellTerminalService
	Cues               controllers.CueService
	// Conversations is nil until a Chat driver is wired; the controller then
	// answers 501 rather than panicking, matching the other optional surfaces.
	Conversations controllers.ConversationService
	// ConversationSearch is the chat full-text index; nil answers 501.
	ConversationSearch controllers.ConversationSearch
	// Settings is the daemon-owned preference surface.
	Settings controllers.SettingsService
	Memories *memories.Service
	CDC      cdc.Source
	Events   cdcSubscriber
	Mobile   *controllers.MobileController
	// Panes relays split-pane requests from agents to the desktop window.
	Panes controllers.PaneService
	// PaneTerminals lets an agent type into and read its session's shell terminals.
	PaneTerminals       controllers.PaneTerminalService
	SessionCapabilities controllers.SessionCapabilityValidator
	SystemChecks        controllers.SystemChecker
	// HostID is this machine's stable, machine-bound identity, served by the
	// unauthenticated GET /api/v1/identity probe so a phone can confirm which
	// machine answered before presenting a credential.
	HostID string
	// Endpoints reports how this daemon can currently be reached, for the
	// phone's endpoint-refresh route.
	Endpoints controllers.EndpointSource
	Installer controllers.Installer
	AgentAuth controllers.AgentAuthService
	// GitHub is the local GitHub PAT + repos surface.
	GitHub controllers.GitHubIdentityService
	// LinkPreview unfurls external URLs for the renderer's hover cards; nil
	// leaves the route answering 501.
	LinkPreview controllers.LinkPreviewService
	// SessionSearch answers the ranked search over past sessions. Nil leaves
	// the route answering 501; the index itself is built by the daemon.
	SessionSearch controllers.SessionSearchService

	// ClientTimeZone records the time zone the desktop app reports, which
	// agent prompts prefer over this daemon's own. Nil disables recording.
	ClientTimeZone *clienttz.Recorder

	// DeviceAccess manages paired credentials.
	DeviceAccess controllers.DeviceAccess
}

// API owns one controller per resource and is the single Register call the
// router invokes to mount the /api/v1 surface.
type API struct {
	cfg           config.Config
	deps          APIDeps
	agents        *controllers.AgentsController
	codexAccounts *controllers.CodexAccountsController
	agentAccounts *controllers.AgentAccountsController
	projects      *controllers.ProjectsController
	sessions      *controllers.SessionsController
	sessionForks  *controllers.SessionForksController
	automations   *controllers.AutomationsController
	desktop       *controllers.DesktopWorkspaceController
	usage         *controllers.UsageController
	prs           *controllers.PRsController
	reviews       *controllers.ReviewsController
	notifications *controllers.NotificationsController
	reports       *controllers.ReportsController
	workQueue     *controllers.WorkQueueController
	coordination  *controllers.CoordinationController
	imports       *controllers.ImportController
	sessionImport *controllers.SessionImportController
	fs            *controllers.FSController
	shellTerms    *controllers.ShellTerminalsController
	cues          *controllers.CuesController
	conversations *controllers.ConversationsController
	settings      *controllers.SettingsController
	memories      *controllers.MemoriesController
	panes         *controllers.PanesController
	system        *controllers.SystemController
	identity      *controllers.IdentityController
	endpoints     *controllers.EndpointsController
	systemInstall *controllers.SystemInstallController
	agentAuth     *controllers.AgentAuthController
	linkPreview   *controllers.LinkPreviewController
	sessionSearch *controllers.SessionSearchController
	github        *controllers.GitHubController
	events        *EventsController
}

// NewAPI constructs the API surface from its dependencies. cfg carries the
// per-request timeout so the REST group can apply it without re-reading the
// environment.
func NewAPI(cfg config.Config, deps APIDeps) *API {
	return newAPIWithLogger(cfg, deps, loggerOrDefault(nil))
}

// newAPIWithLogger carries the daemon logger to controllers that emit service
// errors, so their logs use the same configured handler as the rest of HTTP.
func newAPIWithLogger(cfg config.Config, deps APIDeps, log *slog.Logger) *API {
	passes, _ := deps.Reviews.(controllers.ReviewPassGuard)
	return &API{
		cfg:  cfg,
		deps: deps,
		agents: &controllers.AgentsController{
			Catalog: deps.Agents,
		},
		codexAccounts: &controllers.CodexAccountsController{Svc: deps.CodexAccounts},
		agentAccounts: newAgentAccountsController(deps),
		projects: &controllers.ProjectsController{
			Mgr: deps.Projects, Chat: deps.Conversations,
		},
		sessionForks: &controllers.SessionForksController{Svc: deps.SessionForks},
		sessions: &controllers.SessionsController{
			Workflows:        deps.Workflows,
			Svc:              deps.Sessions,
			MemorySettings:   deps.Settings,
			Insights:         deps.SessionInsights,
			AutoMerge:        deps.TaskAutoMerge,
			TaskGroups:       deps.TaskGroups,
			Budgets:          deps.TaskBudgets,
			Projects:         deps.Projects,
			Activity:         deps.Activity,
			PRRefresh:        deps.PRRefresh,
			DataDir:          cfg.DataDir,
			Usage:            deps.UsageHooks,
			Attachments:      attachmentstore.New(cfg.DataDir),
			ArtifactVersions: deps.ArtifactVersions,
		},
		automations:   &controllers.AutomationsController{Svc: deps.Automations},
		desktop:       &controllers.DesktopWorkspaceController{Svc: deps.DesktopWorkspaces},
		usage:         &controllers.UsageController{Svc: deps.UsageSummary, Log: loggerOrDefault(log), Memory: deps.SessionMemory, Steps: deps.SessionSteps, Pressure: memoryPressure(deps.SessionMemory), Report: deps.UsageReport, LimitHistory: deps.UsageLimitHistory, LimitHistorySetting: deps.UsageLimitSetting},
		prs:           &controllers.PRsController{Svc: deps.PRs},
		reviews:       &controllers.ReviewsController{Svc: deps.Reviews},
		notifications: &controllers.NotificationsController{Svc: deps.Notifications, Stream: deps.NotificationStream},
		reports:       &controllers.ReportsController{Svc: deps.Reports},
		coordination:  &controllers.CoordinationController{Svc: deps.Coordination},
		workQueue:     &controllers.WorkQueueController{Svc: deps.WorkQueue},
		imports:       &controllers.ImportController{Svc: deps.Import},
		sessionImport: &controllers.SessionImportController{Svc: deps.SessionImport},
		fs:            &controllers.FSController{Svc: deps.Directories},
		shellTerms:    &controllers.ShellTerminalsController{Svc: deps.ShellTerminals},
		cues:          &controllers.CuesController{Svc: deps.Cues},
		conversations: &controllers.ConversationsController{Svc: deps.Conversations, Sessions: deps.Sessions, Queue: deps.WorkQueue, ReviewPasses: passes, Renders: attachmentstore.New(cfg.DataDir), Search: deps.ConversationSearch},
		settings:      &controllers.SettingsController{Svc: deps.Settings},
		memories:      &controllers.MemoriesController{Svc: deps.Memories},
		panes:         &controllers.PanesController{Svc: deps.Panes, Terminals: deps.PaneTerminals, Sessions: deps.Sessions, Capabilities: deps.SessionCapabilities},
		system:        &controllers.SystemController{Checks: deps.SystemChecks},
		identity:      &controllers.IdentityController{HostID: deps.HostID},
		endpoints:     &controllers.EndpointsController{Source: deps.Endpoints},
		systemInstall: &controllers.SystemInstallController{Installer: deps.Installer},
		agentAuth:     &controllers.AgentAuthController{Svc: deps.AgentAuth},
		linkPreview:   &controllers.LinkPreviewController{Svc: deps.LinkPreview},
		sessionSearch: &controllers.SessionSearchController{Svc: deps.SessionSearch},
		github:        &controllers.GitHubController{Svc: deps.GitHub},
		events:        &EventsController{Source: deps.CDC, Live: deps.Events},
	}
}

const attachmentUploadHeader = "X-AO-Attachment-Upload"

// setupRoute reports a request that may run the project's Setup steps.
func setupRoute(req *http.Request) bool {
	if req.Method != http.MethodPost {
		return false
	}
	switch chi.RouteContext(req.Context()).RoutePattern() {
	case "/api/v1/sessions", "/api/v1/orchestrators", "/api/v1/sessions/{sessionId}/restore",
		// The first open of an imported chat runs Setup in its new workspace.
		"/api/v1/sessions/{sessionId}/resume-agent",
		// A fork spawns a session, whose Setup runs in its new worktree.
		"/api/v1/sessions/{sessionId}/fork",
		// Tracked creation uses the ordinary session Setup boundary.
		"/api/v1/work-requests":
		return true
	}
	return false
}

// setupRequestBudget is the base budget of a Setup route before its Setup
// steps extend it. A cold spawn fetches the default branch, creates a worktree
// and starts the agent inside one request, which can outlast the general
// REST timeout on a slow machine or a large repository.
// A var only so tests can shorten it.
var setupRequestBudget = 120 * time.Second

// serveWithSetupBudget serves a Setup route under budget, like
// middleware.Timeout, except that the operation may extend the deadline
// (ports.ExtendSpawnRequestBudget) once it knows its Setup steps.
func serveWithSetupBudget(next http.Handler, w http.ResponseWriter, req *http.Request, budget time.Duration) {
	ctx, timedOut, release := ports.NewSpawnRequestContext(req.Context(), budget)
	defer release()
	next.ServeHTTP(w, req.WithContext(ctx))
	if timedOut() {
		w.WriteHeader(http.StatusGatewayTimeout)
	}
}

// Register mounts the bounded /api/v1 REST surface. Long-lived surfaces such
// as muxed terminal streams stay outside this timeout group.
func (a *API) Register(root chi.Router) {
	timeout := a.cfg.RequestTimeout
	if timeout <= 0 {
		timeout = config.DefaultRequestTimeout
	}
	root.Route("/api/v1", func(r chi.Router) {
		// Serve the OpenAPI document from the same origin as the routes it describes.
		r.Get("/openapi.yaml", apispec.ServeYAML)

		r.Group(func(r chi.Router) {
			// Large base64 bodies can spend longer than the ordinary REST budget
			// uploading over a phone connection. Only attachment-bearing requests
			// opt in; ordinary calls to the same routes keep the configured timeout.
			r.Use(func(next http.Handler) http.Handler {
				ordinary := middleware.Timeout(timeout)(next)
				upload := middleware.Timeout(max(timeout, 10*time.Minute))(next)
				clone := middleware.Timeout(max(timeout, 30*time.Minute))(next)
				stackMerge := middleware.Timeout(max(timeout, 3*time.Minute))(next)
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					// A clone downloads the whole repository inside the request,
					// which takes minutes for a large repository.
					if pattern := chi.RouteContext(req.Context()).RoutePattern(); pattern == "/api/v1/projects/clone" ||
						pattern == "/api/v1/projects/clone/prepare" || pattern == "/api/v1/projects/clone/prepare/stream" {
						clone.ServeHTTP(w, req)
						return
					}
					// A stack merge waits up to two minutes for the provider to land
					// it (stackMergeWait in the GitHub adapter), after the layers'
					// own readiness reads.
					if chi.RouteContext(req.Context()).RoutePattern() == "/api/v1/prs/{id}/stack/merge" {
						stackMerge.ServeHTTP(w, req)
						return
					}
					// A spawn, an orchestrator start or a restore runs the project's
					// Setup inside the request, and a Setup step may take far longer
					// than one REST request: the operation extends this budget by its
					// Setup steps' limits once it knows its project.
					if setupRoute(req) {
						budget := max(timeout, setupRequestBudget)
						// Resuming an agent reads its whole native history, which takes
						// over a minute for a large imported Codex thread.
						if attachmentUploadRoute(req) ||
							chi.RouteContext(req.Context()).RoutePattern() == "/api/v1/sessions/{sessionId}/resume-agent" {
							budget = max(timeout, 10*time.Minute)
						}
						serveWithSetupBudget(next, w, req, budget)
						return
					}
					// An import scan reads every local history.
					if attachmentUploadRoute(req) || sessionImportRoute(req) {
						upload.ServeHTTP(w, req)
						return
					}
					ordinary.ServeHTTP(w, req)
				})
			})
			r.Use(clientTimeZoneMiddleware(a.deps.ClientTimeZone))
			// Cover request-scoped launches and setup before they have a durable row.
			r.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.Method != http.MethodGet && req.Method != http.MethodHead && req.URL.Path != "/api/v1/daemon-update" {
						if !a.deps.DispatchGate.Enter() {
							envelope.WriteAPIError(w, req, 503, "unavailable", "UPDATE_IN_PROGRESS", dispatch.ErrPaused.Error(), nil)
							return
						}
						defer a.deps.DispatchGate.Leave()
					}
					next.ServeHTTP(w, req)
				})
			})
			a.agents.Register(r)
			a.codexAccounts.Register(r)
			a.agentAccounts.Register(r)
			a.projects.Register(r)
			a.sessions.Register(r)
			a.sessionForks.Register(r)
			a.automations.Register(r)
			a.desktop.Register(r)
			a.usage.Register(r)
			a.prs.Register(r)
			a.reviews.Register(r)
			a.notifications.Register(r)
			a.reports.Register(r)
			a.coordination.Register(r)
			a.workQueue.Register(r)
			a.imports.Register(r)
			a.sessionImport.Register(r)
			a.fs.Register(r)
			a.shellTerms.Register(r)
			a.cues.Register(r)
			a.conversations.Register(r)
			a.settings.Register(r)
			a.memories.Register(r)
			a.panes.Register(r)
			a.system.Register(r)
			a.identity.Register(r)
			controllers.DaemonUpdateController{HostID: a.deps.HostID, Service: a.deps.DaemonUpdate}.Register(r)
			controllers.HeapProfileController{Service: a.deps.HeapProfiles, Local: localControlRequest}.Register(r)
			(&controllers.GuidesController{}).Register(r)
			a.endpoints.Register(r)
			a.systemInstall.Register(r)
			a.agentAuth.Register(r)
			a.linkPreview.Register(r)
			a.sessionSearch.Register(r)
			a.github.Register(r)
			// Sibling REST controllers plug in here.
		})
		// Long-lived streams intentionally bypass the REST timeout middleware.
		a.notifications.RegisterStream(r)
		a.codexAccounts.RegisterStreams(r)
		a.sessions.RegisterStreams(r)
		a.events.Register(r)
	})
}

// sessionImportRoute covers the scan and the import: both read every chosen history.
func sessionImportRoute(req *http.Request) bool {
	return chi.RouteContext(req.Context()).RoutePattern() == "/api/v1/session-import"
}

func attachmentUploadRoute(req *http.Request) bool {
	if req.Method != http.MethodPost && req.Method != http.MethodPut {
		return false
	}
	route := chi.RouteContext(req.Context()).RoutePattern()
	// This route only accepts attachments.
	if req.Method == http.MethodPost && route == "/api/v1/sessions/{sessionId}/attachments" {
		return true
	}
	if req.Header.Get(attachmentUploadHeader) != "1" {
		return false
	}
	if req.Method == http.MethodPut {
		return route == "/api/v1/projects/{projectId}/work-queue/items/{itemId}"
	}
	switch route {
	case "/api/v1/projects/{projectId}/work-queue/items",
		"/api/v1/sessions",
		"/api/v1/orchestrators/delegate",
		"/api/v1/sessions/{sessionId}/send",
		"/api/v1/sessions/{sessionId}/conversation/messages",
		"/api/v1/sessions/{sessionId}/provider-switch",
		"/api/v1/sessions/{sessionId}/conversation/steer",
		"/api/v1/sessions/{sessionId}/conversation/steer-or-send",
		"/api/v1/sessions/{sessionId}/conversation/turns/{turnId}/queue/edit",
		"/api/v1/reviews/{reviewId}/conversation/messages",
		"/api/v1/prs/{id}/comments":
		return true
	default:
		return false
	}
}

// notFoundJSON returns the locked envelope for unmatched routes. Chi's default
// 404 is a text/plain body; the API surface must answer JSON so consumers can
// parse it uniformly.
func notFoundJSON(w http.ResponseWriter, r *http.Request) {
	envelope.WriteAPIError(w, r, http.StatusNotFound, "not_found", "ROUTE_NOT_FOUND",
		r.Method+" "+r.URL.Path+" has no handler", nil)
}

// methodNotAllowedJSON returns the locked envelope when a method probes a
// known path without a matching verb.
func methodNotAllowedJSON(w http.ResponseWriter, r *http.Request) {
	envelope.WriteAPIError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "METHOD_NOT_ALLOWED",
		r.Method+" not allowed on "+r.URL.Path, nil)
}

// memoryPressure is the memory service's cheap pressure read when it offers
// one; nil leaves the route at 501.
func memoryPressure(svc controllers.SessionMemoryService) controllers.MemoryPressureReader {
	if p, ok := svc.(controllers.MemoryPressureReader); ok {
		return p
	}
	return nil
}

// newAgentAccountsController moves sessions through the session service when
// it can, so a move maps errors like every other session command.
func newAgentAccountsController(deps APIDeps) *controllers.AgentAccountsController {
	c := &controllers.AgentAccountsController{Svc: deps.AgentAccounts}
	if mover, ok := deps.Sessions.(controllers.AgentAccountSessionMover); ok {
		c.Sessions = mover
	}
	return c
}

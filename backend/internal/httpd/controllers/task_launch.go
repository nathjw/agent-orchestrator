package controllers

import (
	"context"
	"net/http"
	"net/url"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/requestscope"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/go-chi/chi/v5"
)

type TaskLaunchQuery struct {
	Worker domain.AgentHarness `query:"worker,omitempty"`
}

type TaskLaunchAutomation struct {
	AutoReview *bool  `json:"autoReview,omitempty" description:"Absent for inheritance, otherwise the explicit task choice."`
	AutoMerge  bool   `json:"autoMerge"`
	Key        string `json:"key" description:"Send as expectedLaunchKey only for this exact pair of choices."`
}

type TaskLaunchResponse struct {
	ReviewerHarnesses []domain.ReviewerHarness          `json:"reviewerHarnesses,omitempty" description:"Supported task reviewer overrides for a paired Implementation launch. Omit reviewers when absent."`
	Automation        []TaskLaunchAutomation            `json:"automation,omitempty" description:"Reviewed direct Implementation policies for a paired operator. Without a matching entry do not submit an Auto Review override."`
	ChatHarnesses     []domain.AgentHarness             `json:"chatHarnesses"`
	Defaults          sessionmanager.TaskLaunchDefaults `json:"defaults"`
	Outputs           []domain.RequestedOutput          `json:"outputs"`
}
type StandaloneLaunchResponse struct {
	ChatHarnesses []domain.AgentHarness         `json:"chatHarnesses"`
	Worker        domain.AgentHarness           `json:"worker"`
	Memories      sessionmanager.LaunchMemories `json:"memories"`
}

type TaskReceiptParam struct {
	ClientRequestID string `path:"clientRequestId"`
}
type TaskReceiptResponse struct {
	ProjectID       domain.ProjectID `json:"projectId"`
	ClientRequestID string           `json:"clientRequestId"`
	SessionID       domain.SessionID `json:"sessionId" description:"Empty if no task has been recorded for this request."`
}
type taskLaunchService interface {
	TaskLaunchDefaults(context.Context, domain.ProjectID, domain.AgentHarness) (sessionmanager.TaskLaunchDefaults, error)
	TaskReceipt(context.Context, domain.ProjectID, string) (domain.SessionID, error)
}

type standaloneLaunchService interface {
	StandaloneLaunch(context.Context, domain.AgentHarness) sessionmanager.LaunchMemories
	StandaloneReceipt(context.Context, string) (domain.SessionID, error)
}

func pairedDevice(ctx context.Context) bool {
	cred := requestscope.CredentialFrom(ctx)
	return requestscope.IsLAN(ctx) && cred.Kind == requestscope.CredentialDevice && cred.DeviceID != ""
}

func launchOperator(r *http.Request) bool {
	ctx := r.Context()
	return !caller.HasAgentScope(ctx) && caller.From(ctx) == "" && r.Header.Get(caller.Header) == ""
}

func allowLaunchControl(w http.ResponseWriter, r *http.Request) bool {
	if !launchOperator(r) {
		envelope.WriteAPIError(w, r, 403, "forbidden", "TASK_LAUNCH_CONTROL", "Use an operator connection", nil)
		return false
	}
	return true
}

func (c *SessionsController) chatHarnesses() []domain.AgentHarness {
	chat := []domain.AgentHarness{}
	if c.MemorySettings != nil {
		chat = append(chat, c.MemorySettings.ChatHarnesses(domain.AllHarnesses)...)
	}
	return chat
}

func (c *SessionsController) standaloneLaunch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !allowLaunchControl(w, r) {
		return
	}
	svc, ok := c.Svc.(standaloneLaunchService)
	if !ok {
		apispec.NotImplemented(w, r, "GET", r.URL.Path)
		return
	}
	id := chi.URLParam(r, "clientRequestId")
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) > 0 && (id != "" || len(query) != 1 || len(query["worker"]) != 1) {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_STANDALONE_SCOPE", "Only the standalone preview accepts a worker selection", nil))
		return
	}
	if id != "" {
		writeLaunchReceipt(w, r, "", id, svc.StandaloneReceipt)
		return
	}
	worker := domain.AgentHarness(query.Get("worker"))
	envelope.WriteJSON(w, 200, StandaloneLaunchResponse{ChatHarnesses: c.chatHarnesses(), Worker: worker, Memories: svc.StandaloneLaunch(r.Context(), worker)})
}

func writeLaunchReceipt(w http.ResponseWriter, r *http.Request, project domain.ProjectID, id string, lookup func(context.Context, string) (domain.SessionID, error)) {
	// chi uses RawPath for non-default escapes. Decode once so "a/b"
	// and the literal "a%2Fb" can never resolve each other's receipts.
	var err error
	if r.URL.RawPath != "" {
		id, err = url.PathUnescape(id)
	}
	if err != nil || id == "" || !validClientRequestID(id) {
		envelope.WriteError(w, r, apierr.Invalid("INVALID_CLIENT_REQUEST_ID", "Invalid creation ID", nil))
		return
	}
	session, err := lookup(r.Context(), id)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, 200, TaskReceiptResponse{ProjectID: project, ClientRequestID: id, SessionID: session})
}

func (c *SessionsController) taskLaunch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !allowLaunchControl(w, r) {
		return
	}
	ctx := r.Context()
	svc, ok := c.Svc.(taskLaunchService)
	if !ok {
		apispec.NotImplemented(w, r, "GET", r.URL.Path)
		return
	}
	project := queueProject(r)
	if id := chi.URLParam(r, "clientRequestId"); id != "" {
		writeLaunchReceipt(w, r, project, id, func(ctx context.Context, request string) (domain.SessionID, error) {
			return svc.TaskReceipt(ctx, project, request)
		})
		return
	}
	defaults, err := svc.TaskLaunchDefaults(ctx, project, domain.AgentHarness(r.URL.Query().Get("worker")))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	response := TaskLaunchResponse{ChatHarnesses: c.chatHarnesses(), Defaults: defaults, Outputs: []domain.RequestedOutput{"plan", "exploration", domain.RequestedOutputArtifact, "work_proposals"}}
	if pairedDevice(ctx) && defaults.Worker.IsKnown() {
		response.ReviewerHarnesses = domain.AllReviewerHarnesses
		for _, review := range []*bool{nil, new(false), new(true)} {
			for _, merge := range []bool{false, true} {
				response.Automation = append(response.Automation, TaskLaunchAutomation{AutoReview: review, AutoMerge: merge, Key: defaults.AutomationKey(review, merge)})
			}
		}
	}
	envelope.WriteJSON(w, 200, response)
}

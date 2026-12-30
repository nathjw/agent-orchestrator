package controllers

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type taskWorkflowService interface {
	TaskWorkflow(context.Context, domain.SessionID) (domain.TaskWorkflow, error)
	ApplyTaskCommand(context.Context, taskworkflow.Request) (domain.TaskWorkflow, error)
	RecoverTaskOperation(context.Context, domain.SessionID, string) (domain.TaskWorkflow, error)
}

func (c *SessionsController) workflowService(w http.ResponseWriter, r *http.Request) (taskWorkflowService, bool) {
	svc, ok := c.Svc.(taskWorkflowService)
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TASK_WORKFLOW_UNAVAILABLE", "Task workflow is unavailable", nil)
	}
	return svc, ok
}
func (c *SessionsController) taskWorkflow(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.workflowService(w, r)
	if !ok {
		return
	}
	task, err := svc.TaskWorkflow(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskWorkflowResponse{Task: task})
}
func (c *SessionsController) taskCommand(w http.ResponseWriter, r *http.Request) {
	var in TaskCommandRequest
	if err := decodeJSONStrict(r, &in); err != nil || strings.TrimSpace(in.RequestID) == "" || len(in.RequestID) > 200 || in.ExpectedRevision < 0 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_TASK_COMMAND", "A request ID and nonnegative expected revision are required", nil)
		return
	}
	switch in.Command {
	case domain.TaskHold, domain.TaskReleaseHold, domain.TaskComplete, domain.TaskArchive, domain.TaskStopAndArchive, domain.TaskReopen, domain.TaskRestore:
	default:
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_TASK_COMMAND", "Unknown task command", nil)
		return
	}
	if in.Command == domain.TaskComplete && in.Reason != "accepted" && in.Reason != "prs_settled" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_TASK_ACCEPTANCE", "Completion requires accepted delivery or settled PRs", nil)
		return
	}
	svc, ok := c.workflowService(w, r)
	if !ok {
		return
	}
	task, err := svc.ApplyTaskCommand(r.Context(), taskworkflow.Request{TaskID: sessionID(r), RequestID: in.RequestID, Command: in.Command, Reason: in.Reason, ExpectedRevision: in.ExpectedRevision})
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskWorkflowResponse{Task: task})
}
func (c *SessionsController) recoverTaskOperation(w http.ResponseWriter, r *http.Request) {
	var in RecoverTaskOperationRequest
	if err := decodeJSONStrict(r, &in); err != nil || strings.TrimSpace(in.OperationID) == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_TASK_OPERATION", "An operation ID is required", nil)
		return
	}
	svc, ok := c.workflowService(w, r)
	if !ok {
		return
	}
	task, err := svc.RecoverTaskOperation(r.Context(), sessionID(r), in.OperationID)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskWorkflowResponse{Task: task})
}

func (c *SessionsController) deliverPlanningResult(w http.ResponseWriter, r *http.Request) {
	var input DeliverPlanningResultRequest
	if err := decodeJSONStrict(r, &input); err != nil || input.Validate() != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_PLANNING_RESULT", domain.ErrPlanningResultInvalid.Error(), nil)
		return
	}
	svc, ok := c.Svc.(interface {
		DeliverPlanningResult(context.Context, domain.SessionID, domain.PlanningDelivery) (domain.TaskWorkflow, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TASK_WORKFLOW_UNAVAILABLE", "Planning delivery is unavailable", nil)
		return
	}
	task, err := svc.DeliverPlanningResult(r.Context(), sessionID(r), input)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskWorkflowResponse{Task: task})
}

func (c *SessionsController) reviewSettings(w http.ResponseWriter, r *http.Request) {
	var in ReviewSettingsRequest
	if err := decodeJSONStrict(r, &in); err != nil || in.ExpectedRevision < 1 || in.AutoArchiveOnMerge == nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_REVIEW_SETTINGS", "An archive preference and positive expected revision are required", nil)
		return
	}
	svc, ok := c.Svc.(interface {
		SetReviewAutoArchive(context.Context, domain.SessionID, bool, int64) (domain.TaskWorkflow, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TASK_WORKFLOW_UNAVAILABLE", "Review settings are unavailable", nil)
		return
	}
	task, err := svc.SetReviewAutoArchive(r.Context(), sessionID(r), *in.AutoArchiveOnMerge, in.ExpectedRevision)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskWorkflowResponse{Task: task})
}

func (c *SessionsController) taskTypes(w http.ResponseWriter, r *http.Request) {
	envelope.WriteJSON(w, http.StatusOK, TaskTypesResponse{Types: domain.TaskTypeOptions()})
}

func (c *SessionsController) switchToImplementation(w http.ResponseWriter, r *http.Request) {
	var input SwitchToImplementationRequest
	if err := decodeJSONStrict(r, &input); err != nil || input.ExpectedRevision < 1 {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_TASK_REVISION", "A positive expected revision is required", nil)
		return
	}
	svc, ok := c.Svc.(interface {
		SwitchWorkflow(context.Context, domain.SessionID, int64, string) (domain.TaskWorkflow, error)
	})
	if !ok {
		envelope.WriteAPIError(w, r, http.StatusConflict, "conflict", "TASK_WORKFLOW_UNAVAILABLE", "Workflow changes are unavailable", nil)
		return
	}
	task, err := svc.SwitchWorkflow(r.Context(), sessionID(r), input.ExpectedRevision, input.WorkflowRef)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskWorkflowResponse{Task: task})
}

func (c *SessionsController) inbox(w http.ResponseWriter, r *http.Request) {
	if c.Workflows == nil || c.Workflows.Store == nil {
		envelope.WriteAPIError(w, r, http.StatusNotImplemented, "not_implemented", "INBOX_UNAVAILABLE", "Inbox unavailable", nil)
		return
	}
	q := r.URL.Query()
	view, project := q.Get("view"), q.Get("project")
	page, err := strconv.ParseInt(q.Get("page"), 10, 32)
	if err != nil || page < 1 || page > 1000 || len(project) > 256 || view != "activity" && (view != "attention" || project != "") {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_QUERY", "Invalid inbox view, project or page", nil)
		return
	}
	entries, more, snapshot, err := c.Workflows.Inbox(r.Context(), view == "activity", project, page)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, InboxResponse{Entries: entries, HasMore: more, ActivitySnapshot: snapshot})
}

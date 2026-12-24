package controllers

import (
	"context"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

// CoordinationService owns durable work submission and read-only inspection.
type CoordinationService interface {
	Submit(context.Context, coordinationsvc.Input) (domain.CoordinationWork, error)
	Get(context.Context, string) (domain.CoordinationWork, error)
	List(context.Context, domain.SessionID, int) ([]domain.CoordinationWork, error)
}

// CoordinationController exposes daemon-owned turn completion requests.
type CoordinationController struct{ Svc CoordinationService }

// Register mounts the same authenticated app API on its existing listeners.
func (c *CoordinationController) Register(r chi.Router) {
	r.Post("/work-requests", c.submit)
	r.Get("/work-requests", c.list)
	r.Get("/work-requests/{requestId}", c.get)
	r.Get("/work-requests/{requestId}/result", c.result)
	r.Post("/work-progress", c.progress)
	r.Post("/work-pauses", c.pauseRequest)
	r.Get("/work-pauses/{pauseId}", c.pauseGet)
	r.Post("/work-pauses/{pauseId}/ack", c.pauseAction("ack"))
	r.Post("/work-pauses/{pauseId}/resume", c.pauseAction("resume"))
	r.Post("/work-pauses/{pauseId}/cancel", c.pauseAction("cancel"))
	r.Post("/work-joins", c.join)
}

func (c *CoordinationController) join(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(interface {
		Join(context.Context, coordinationsvc.JoinInput) (domain.CoordinationWork, error)
	})
	if !ok {
		apispec.NotImplemented(w, r, http.MethodPost, "/api/v1/work-joins")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	var input CoordinationJoinRequest
	if err := decodeJSONStrict(r, &input); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid joined assignment", nil)
		return
	}
	work, err := svc.Join(r.Context(), coordinationsvc.JoinInput(input))
	if err != nil {
		if work.ID != "" {
			accepted := apierr.New(apierr.KindUnavailable, "WORK_ACCEPTED_PENDING", "Join was recorded; inspect or retry its original request ID", map[string]any{"workRequestId": work.ID})
			accepted.Cause = err
			err = accepted
		}
		envelope.WriteErrorWithCode(w, r, err, "WORK_JOIN_FAILED", "Unable to register the joined assignment")
		return
	}
	envelope.WriteJSON(w, http.StatusAccepted, CoordinationWorkResponse{Request: work})
}

func (c *CoordinationController) result(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(interface {
		Result(context.Context, string) (coordinationsvc.Result, error)
	})
	if !ok {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/work-requests/{requestId}/result")
		return
	}
	result, err := svc.Result(r.Context(), chi.URLParam(r, "requestId"))
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "WORK_RESULT_READ_FAILED", "Unable to read this request's final response")
		return
	}
	envelope.WriteJSON(w, http.StatusOK, CoordinationResultResponse(result))
}

func (c *CoordinationController) progress(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(interface {
		Progress(context.Context, coordinationsvc.ProgressInput) (coordinationsvc.ProgressResult, error)
	})
	if !ok {
		apispec.NotImplemented(w, r, http.MethodPost, "/api/v1/work-progress")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32768)
	var input CoordinationProgressRequest
	if err := decodeJSONStrict(r, &input); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid progress notice", nil)
		return
	}
	result, err := svc.Progress(r.Context(), coordinationsvc.ProgressInput(input))
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "PROGRESS_FAILED", "Unable to record progress")
		return
	}
	envelope.WriteJSON(w, http.StatusCreated, CoordinationProgressResponse(result))
}

func (c *CoordinationController) submit(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, http.MethodPost, "/api/v1/work-requests")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var input SubmitCoordinationRequest
	if err := decodeJSONStrict(r, &input); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid work request body", nil)
		return
	}

	if input.Spawn != nil && input.Spawn.WorkflowPublisher != nil && !allowWorkflowPublisher(w, r) {
		return
	}
	work, err := c.Svc.Submit(r.Context(), input.input())
	if err != nil {
		if work.ID != "" {
			accepted := apierr.New(apierr.KindUnavailable, "WORK_ACCEPTED_PENDING", "Work was recorded; inspect or retry its original request ID", map[string]any{"workRequestId": work.ID})
			accepted.Cause = err
			err = accepted
		}
		envelope.WriteErrorWithCode(w, r, err, "WORK_REQUEST_FAILED", "Unable to accept work request")
		return
	}
	envelope.WriteJSON(w, http.StatusAccepted, CoordinationWorkResponse{Request: work})
}

func (c *CoordinationController) get(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/work-requests/{requestId}")
		return
	}
	work, err := c.Svc.Get(r.Context(), chi.URLParam(r, "requestId"))
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "WORK_REQUEST_READ_FAILED", "Unable to read work request")
		return
	}
	envelope.WriteJSON(w, http.StatusOK, CoordinationWorkResponse{Request: work})
}

func (c *CoordinationController) list(w http.ResponseWriter, r *http.Request) {
	if c.Svc == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/work-requests")
		return
	}
	caller := r.URL.Query().Get("callerSessionId")
	limit := 100
	if value := r.URL.Query().Get("limit"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 1000 {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "INVALID_WORK_LIMIT", "limit must be between 1 and 1000", nil)
			return
		}
		limit = parsed
	}
	if caller == "" {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "validation", "WORK_CALLER_REQUIRED", "callerSessionId is required", nil)
		return
	}
	rows, err := c.Svc.List(r.Context(), domain.SessionID(caller), limit)
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "WORK_REQUEST_LIST_FAILED", "Unable to list work requests")
		return
	}
	if rows == nil {
		rows = []domain.CoordinationWork{}
	}
	envelope.WriteJSON(w, http.StatusOK, ListCoordinationWorkResponse{Requests: rows})
}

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
	work, err := c.Svc.Submit(r.Context(), coordinationsvc.Input(input))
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

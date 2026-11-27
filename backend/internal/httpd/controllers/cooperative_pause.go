package controllers

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

type cooperativePauseService interface {
	RequestPause(context.Context, coordinationsvc.PauseInput) (domain.CooperativePause, error)
	GetPause(context.Context, string) (domain.CooperativePause, error)
	ActOnPause(context.Context, string, string, coordinationsvc.PauseAction) (domain.CooperativePause, error)
}

func (c *CoordinationController) pauseRequest(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(cooperativePauseService)
	if !ok {
		apispec.NotImplemented(w, r, http.MethodPost, "/api/v1/work-pauses")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var in CooperativePauseRequest
	if err := decodeJSONStrict(r, &in); err != nil {
		envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid pause request", nil)
		return
	}
	p, err := svc.RequestPause(r.Context(), coordinationsvc.PauseInput(in))
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "PAUSE_REQUEST_FAILED", "Unable to request checkpoint pause")
		return
	}
	envelope.WriteJSON(w, http.StatusAccepted, CooperativePauseResponse{Pause: p})
}

func (c *CoordinationController) pauseGet(w http.ResponseWriter, r *http.Request) {
	svc, ok := c.Svc.(cooperativePauseService)
	if !ok {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/work-pauses/{pauseId}")
		return
	}
	p, err := svc.GetPause(r.Context(), chi.URLParam(r, "pauseId"))
	if err != nil {
		envelope.WriteErrorWithCode(w, r, err, "PAUSE_READ_FAILED", "Unable to read pause")
		return
	}
	envelope.WriteJSON(w, http.StatusOK, CooperativePauseResponse{Pause: p})
}

func (c *CoordinationController) pauseAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		svc, ok := c.Svc.(cooperativePauseService)
		if !ok {
			apispec.NotImplemented(w, r, http.MethodPost, "/api/v1/work-pauses/{pauseId}/"+action)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		var in CooperativePauseAction
		if err := decodeJSONStrict(r, &in); err != nil {
			envelope.WriteAPIError(w, r, http.StatusBadRequest, "bad_request", "INVALID_JSON", "Invalid pause action", nil)
			return
		}
		p, err := svc.ActOnPause(r.Context(), chi.URLParam(r, "pauseId"), action, coordinationsvc.PauseAction(in))
		if err != nil {
			envelope.WriteErrorWithCode(w, r, err, "PAUSE_ACTION_FAILED", "Unable to change pause")
			return
		}
		envelope.WriteJSON(w, http.StatusAccepted, CooperativePauseResponse{Pause: p})
	}
}

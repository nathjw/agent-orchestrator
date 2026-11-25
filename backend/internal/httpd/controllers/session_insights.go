package controllers

import (
	"context"
	"net/http"
	"strconv"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apispec"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/envelope"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/sessioninsights"
)

// SessionInsightsService is optional and entirely read-only.
type SessionInsightsService interface {
	TaskUsage(context.Context, domain.ProjectID) ([]sessioninsights.TaskUsage, error)
	Context(context.Context, domain.SessionID) (sessioninsights.ContextView, error)
	Timeline(context.Context, domain.SessionID, int64) (sessioninsights.TimelineView, error)
}

func (c *SessionsController) sessionContext(w http.ResponseWriter, r *http.Request) {
	if c.Insights == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/context")
		return
	}
	out, err := c.Insights.Context(r.Context(), sessionID(r))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionContextResponse(out))
}
func (c *SessionsController) sessionTimeline(w http.ResponseWriter, r *http.Request) {
	if c.Insights == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/sessions/{sessionId}/timeline")
		return
	}
	before := int64(0)
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before < 0 {
			envelope.WriteError(w, r, apierr.Invalid("INVALID_SEQUENCE", "before must be a non-negative sequence", nil))
			return
		}
	}
	out, err := c.Insights.Timeline(r.Context(), sessionID(r), before)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionTimelineResponse(out))
}

func (c *SessionsController) taskUsage(w http.ResponseWriter, r *http.Request) {
	if c.Insights == nil {
		apispec.NotImplemented(w, r, http.MethodGet, "/api/v1/usage/tasks")
		return
	}
	out, err := c.Insights.TaskUsage(r.Context(), domain.ProjectID(r.URL.Query().Get("projectId")))
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, TaskUsageResponse{Tasks: out})
}

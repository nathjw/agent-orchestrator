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
	"github.com/aoagents/agent-orchestrator/backend/internal/service/sessioninsights"
)

// SessionInsightsService is optional and entirely read-only.
type SessionInsightsService interface {
	ChatCosts(context.Context, domain.ConversationOwner) (sessioninsights.ChatCosts, error)
	TaskUsage(context.Context, domain.ProjectID) ([]sessioninsights.TaskUsage, error)
	Context(context.Context, domain.SessionID) (sessioninsights.ContextView, error)
	ReviewContext(context.Context, string) (sessioninsights.ContextView, error)
	ReviewTimeline(context.Context, string, int64) (sessioninsights.TimelineView, error)
	Timeline(context.Context, domain.SessionID, int64) (sessioninsights.TimelineView, error)
}

func (c *SessionsController) sessionContext(w http.ResponseWriter, r *http.Request) {
	if c.Insights == nil {
		path := "/api/v1/sessions/{sessionId}/context"
		if chi.URLParam(r, "reviewId") != "" {
			path = "/api/v1/reviews/{reviewId}/context"
		}
		apispec.NotImplemented(w, r, http.MethodGet, path)
		return
	}
	var out sessioninsights.ContextView
	var err error
	if id := chi.URLParam(r, "reviewId"); id != "" {
		out, err = c.Insights.ReviewContext(r.Context(), id)
	} else {
		out, err = c.Insights.Context(r.Context(), sessionID(r))
	}
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, SessionContextResponse(out))
}
func (c *SessionsController) sessionTimeline(w http.ResponseWriter, r *http.Request) {
	if c.Insights == nil {
		path := "/api/v1/sessions/{sessionId}/timeline"
		if chi.URLParam(r, "reviewId") != "" {
			path = "/api/v1/reviews/{reviewId}/timeline"
		}
		apispec.NotImplemented(w, r, http.MethodGet, path)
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
	var out sessioninsights.TimelineView
	var err error
	if id := chi.URLParam(r, "reviewId"); id != "" {
		out, err = c.Insights.ReviewTimeline(r.Context(), id, before)
	} else {
		out, err = c.Insights.Timeline(r.Context(), sessionID(r), before)
	}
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

func (c *SessionsController) chatCosts(w http.ResponseWriter, r *http.Request) {
	path := "/api/v1/sessions/{sessionId}/chat-costs"
	owner := domain.SessionConversationOwner(sessionID(r))
	if id := chi.URLParam(r, "reviewId"); id != "" {
		path = "/api/v1/reviews/{reviewId}/chat-costs"
		owner = domain.ReviewConversationOwner(id)
	}
	if c.Insights == nil {
		apispec.NotImplemented(w, r, http.MethodGet, path)
		return
	}
	out, err := c.Insights.ChatCosts(r.Context(), owner)
	if err != nil {
		envelope.WriteError(w, r, err)
		return
	}
	envelope.WriteJSON(w, http.StatusOK, ChatCostsResponse(out))
}

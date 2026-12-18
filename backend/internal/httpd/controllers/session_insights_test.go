package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/sessioninsights"
)

type inspectionService struct {
	id       domain.SessionID
	reviewID string
	before   int64
	err      error
}

func (f *inspectionService) Context(_ context.Context, id domain.SessionID) (sessioninsights.ContextView, error) {
	f.id = id
	return sessioninsights.ContextView{SessionID: id}, f.err
}
func (f *inspectionService) Timeline(_ context.Context, id domain.SessionID, before int64) (sessioninsights.TimelineView, error) {
	f.id = id
	f.before = before
	return sessioninsights.TimelineView{SessionID: id, Items: []sessioninsights.TimelineItem{}}, f.err
}
func (f *inspectionService) ReviewContext(_ context.Context, id string) (sessioninsights.ContextView, error) {
	f.reviewID = id
	return sessioninsights.ContextView{SessionID: domain.SessionID(id)}, f.err
}
func (f *inspectionService) ReviewTimeline(_ context.Context, id string, before int64) (sessioninsights.TimelineView, error) {
	f.reviewID, f.before = id, before
	return sessioninsights.TimelineView{SessionID: domain.SessionID(id)}, f.err
}
func (f *inspectionService) ChatCosts(_ context.Context, owner domain.ConversationOwner) (sessioninsights.ChatCosts, error) {
	if owner.Kind == domain.ConversationOwnerReview {
		f.reviewID = owner.ID
	} else {
		f.id = domain.SessionID(owner.ID)
	}
	return sessioninsights.ChatCosts{Turns: []sessioninsights.ChatTurnCost{}}, f.err
}
func (f *inspectionService) TaskUsage(context.Context, domain.ProjectID) ([]sessioninsights.TaskUsage, error) {
	return []sessioninsights.TaskUsage{}, f.err
}
func TestInspectionHTTPScopesPaginationAndErrors(t *testing.T) {
	svc := &inspectionService{}
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	(&controllers.SessionsController{Insights: svc}).Register(r)
	for _, path := range []string{"/sessions/child/chat-costs", "/sessions/child/context", "/sessions/child/timeline?before=23", "/usage/tasks?projectId=default"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
	}
	if svc.id != "child" || svc.before != 23 {
		t.Fatal("lost scope", svc)
	}
	for _, value := range []string{"-1", "bad", "9223372036854775808"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/child/timeline?before="+value, nil))
		if w.Code != 400 || !strings.Contains(w.Body.String(), "INVALID_SEQUENCE") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	svc.err = apierr.NotFound("SESSION_NOT_FOUND", "Missing session")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/missing/context", nil))
	if w.Code != 404 || !strings.Contains(w.Body.String(), "SESSION_NOT_FOUND") || !strings.Contains(w.Body.String(), "requestId") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestReviewInspectionHTTPScopesPaginationAndErrors(t *testing.T) {
	svc := &inspectionService{}
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	(&controllers.SessionsController{Insights: svc}).Register(r)
	for _, path := range []string{"/reviews/reviewer/chat-costs", "/reviews/reviewer/context", "/reviews/reviewer/timeline?before=42"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK || svc.reviewID != "reviewer" || svc.id != "" {
			t.Fatalf("lost reviewer scope: %s %d %s %+v", path, w.Code, w.Body.String(), svc)
		}
	}
	if svc.before != 42 {
		t.Fatal("lost pagination", svc.before)
	}
	for _, value := range []string{"-1", "bad", "9223372036854775808"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/reviews/reviewer/timeline?before="+value, nil))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "INVALID_SEQUENCE") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	svc.err = apierr.NotFound("REVIEW_NOT_FOUND", "Missing reviewer")
	for _, suffix := range []string{"context", "timeline", "chat-costs"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/reviews/missing/"+suffix, nil))
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "REVIEW_NOT_FOUND") || !strings.Contains(w.Body.String(), "requestId") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

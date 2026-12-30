package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
)

type stopSessionService struct {
	*fakeSessionService
	selection sessionsvc.StopAgentsRequest
	err       error
}

func (s *stopSessionService) StopAgents(_ context.Context, selection sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error) {
	s.selection = selection
	return sessionsvc.StopAgentsResult{Agents: []sessionsvc.StoppedAgent{{SessionID: "lead", State: "stopped"}, {SessionID: "child", State: "failed", ErrorCode: "RUNTIME_UNCONFIRMED", Error: "Could not confirm shutdown"}}}, s.err
}

func TestStopAgentsHTTPReturnsScopedPartialResults(t *testing.T) {
	svc := &stopSessionService{fakeSessionService: newFakeSessionService()}
	r := chi.NewRouter()
	(&controllers.SessionsController{Svc: svc}).Register(r)
	req := httptest.NewRequest(http.MethodPost, "/sessions/stop-agents", strings.NewReader(`{"scope":"task","sessionId":"lead"}`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || svc.selection.Scope != "task" || svc.selection.SessionID != "lead" || !strings.Contains(w.Body.String(), `"state":"failed"`) {
		t.Fatal(w.Code, w.Body.String(), svc.selection)
	}
	for _, body := range []string{`{`, strings.Repeat("x", 5000)} {
		w = httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/stop-agents", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	svc.err = apierr.Conflict("STOP_IN_PROGRESS", "Another operation is in progress", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/stop-agents", strings.NewReader(`{"scope":"host"}`)))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "STOP_IN_PROGRESS") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestAndroidAgentRevisionQuery(t *testing.T) {
	r := chi.NewRouter()
	(&controllers.SessionsController{Svc: &stopSessionService{fakeSessionService: newFakeSessionService()}}).Register(r)
	for _, path := range []string{"/sessions/stop-agents", "/sessions/lead/resume-agent", "/orchestrators"} {
		for _, value := range []string{"", "malformed", strings.Repeat("a", 64) + "&expectedAgentRevision="} {
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path+"?expectedAgentRevision="+value, nil))
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "INVALID_AGENT_REVISION") {
				t.Fatal(path, w.Code, w.Body.String())
			}
		}
	}
}

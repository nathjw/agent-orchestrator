package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
)

type reminderSessionService struct {
	*fakeSessionService
	id  domain.SessionID
	err error
}

func (s *reminderSessionService) RemindOrchestrator(_ context.Context, id domain.SessionID) error {
	s.id = id
	return s.err
}

func TestRemindOrchestratorHTTP(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"accepted", nil, http.StatusNoContent, ""},
		{"worker", apierr.Invalid("NOT_ORCHESTRATOR", "not an orchestrator", nil), http.StatusBadRequest, "NOT_ORCHESTRATOR"},
		{"missing", apierr.NotFound("SESSION_NOT_FOUND", "session not found"), http.StatusNotFound, "SESSION_NOT_FOUND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &reminderSessionService{fakeSessionService: newFakeSessionService(), err: tc.err}
			router := chi.NewRouter()
			(&controllers.SessionsController{Svc: svc}).Register(router)
			res := httptest.NewRecorder()
			router.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/orchestrators/mer-orch/remind", nil))
			if res.Code != tc.status || svc.id != "mer-orch" || (tc.code != "" && !strings.Contains(res.Body.String(), tc.code)) {
				t.Fatalf("%d %s (target %s)", res.Code, res.Body.String(), svc.id)
			}
		})
	}
}

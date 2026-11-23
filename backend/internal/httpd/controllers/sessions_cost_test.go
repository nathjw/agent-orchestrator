package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

type costSessionService struct {
	SessionService
	cost domain.SessionCost
	err  error
	id   domain.SessionID
}

func (s *costSessionService) SessionCost(_ context.Context, id domain.SessionID) (domain.SessionCost, error) {
	s.id = id
	return s.cost, s.err
}

func TestSessionCostRouteAndErrorEnvelope(t *testing.T) {
	amount := 1.25
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{"cost", nil, http.StatusOK},
		{"missing", apierr.NotFound("SESSION_NOT_FOUND", "Session not found"), http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &costSessionService{cost: domain.SessionCost{Supported: true, Amount: &amount, Currency: "USD", Source: "status-line"}, err: tc.err}
			controller := &SessionsController{Svc: svc}
			router := chi.NewRouter()
			router.Route("/api/v1", controller.Register)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/mer-7/cost", nil))
			if w.Code != tc.code || svc.id != "mer-7" {
				t.Fatalf("status = %d, session = %s, body = %s", w.Code, svc.id, w.Body.String())
			}
			if tc.err != nil {
				if !strings.Contains(w.Body.String(), "SESSION_NOT_FOUND") {
					t.Fatal("lost daemon error envelope")
				}
				return
			}
			var cost SessionCostResponse
			if err := json.Unmarshal(w.Body.Bytes(), &cost); err != nil || cost.Amount == nil || *cost.Amount != amount || cost.Source != "status-line" {
				t.Fatalf("cost = %+v, err = %v", cost, err)
			}
		})
	}
}

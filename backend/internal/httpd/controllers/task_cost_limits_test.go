package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
)

type budgetStore struct {
	taskbudget.Store
	limit  *int64
	h      domain.AgentHarness
	counts bool
}

func (s *budgetStore) SetTaskCostLimit(_ context.Context, id domain.SessionID, v *int64) (domain.TaskCostLimit, error) {
	s.limit = v
	return domain.TaskCostLimit{TaskID: id, MaxCostUSD: v}, nil
}
func (s *budgetStore) TaskCostLimit(_ context.Context, id domain.SessionID) (domain.TaskCostLimit, error) {
	return domain.TaskCostLimit{TaskID: id, MaxCostUSD: s.limit}, nil
}
func (s *budgetStore) SetHarnessCostSetting(_ context.Context, h domain.AgentHarness, v bool) error {
	s.h = h
	s.counts = v
	return nil
}
func (s *budgetStore) HarnessCostSettings(context.Context) ([]domain.HarnessCostSetting, error) {
	return []domain.HarnessCostSetting{{Harness: s.h, CountsTowardsLimit: s.counts}}, nil
}
func TestTaskCostLimitHTTPValidationAndUnlimited(t *testing.T) {
	st := &budgetStore{}
	r := chi.NewRouter()
	(&controllers.SessionsController{Budgets: &taskbudget.Service{Store: st}}).Register(r)
	for _, tc := range []struct {
		body   string
		status int
	}{{`{"maxCostUsd":25}`, 200}, {`{"maxCostUsd":null}`, 200}, {`{"maxCostUsd":0}`, 200}, {`{}`, 400}, {`{"maxCostUsd":-1}`, 400}, {`{"maxCostUsd":1.2}`, 400}, {`{"maxCostUsd":"$10"}`, 400}, {`{"maxCostUsd":1000000001}`, 400}, {`{"maxCostUsd":10,"unknown":true}`, 400}} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/task/cost-limit", strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.body, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/settings/harness-costs", strings.NewReader(`{"harness":"codex","countsTowardsLimit":false}`)))
	if w.Code != 200 || st.h != domain.HarnessCodex || st.counts {
		t.Fatalf("setting %d %s", w.Code, w.Body.String())
	}
}

func TestHarnessCostSettingRequiresExplicitBoolean(t *testing.T) {
	st := &budgetStore{}
	r := chi.NewRouter()
	(&controllers.SessionsController{Budgets: &taskbudget.Service{Store: st}}).Register(r)
	for _, body := range []string{`{"harness":"codex"}`, `{"harness":"codex","countsTowardsLimit":null}`, `{"harness":"unsupported","countsTowardsLimit":true}`} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/settings/harness-costs", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
}

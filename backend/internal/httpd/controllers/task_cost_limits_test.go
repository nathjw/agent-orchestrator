package controllers_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
)

type budgetStore struct {
	taskbudget.Store
	setErr error
	limit  *int64
	h      domain.AgentHarness
	counts bool
}

func (s *budgetStore) SetTaskCostLimit(_ context.Context, id domain.SessionID, v *int64) (domain.TaskCostLimit, error) {
	if s.setErr != nil {
		return domain.TaskCostLimit{}, s.setErr
	}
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

type guardedBudgetSessions struct {
	controllers.SessionService
	blocked interface {
		TaskAgentInputBlocked(context.Context, domain.SessionID) (bool, error)
	}
}

func (s guardedBudgetSessions) TaskAgentMutationAllowed(ctx context.Context, id domain.SessionID) error {
	blocked, err := s.blocked.TaskAgentInputBlocked(ctx, id)
	if err != nil {
		return err
	}
	if blocked {
		return domain.ErrTaskAgentReadOnly
	}
	return nil
}
func TestTaskCostLimitGuardAllowsRecoveryOnly(t *testing.T) {
	for _, body := range []string{`{"maxCostUsd":25}`, `{"maxCostUsd":null}`} {
		t.Run(body, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, Harness: domain.HarnessCodex, CreatedAt: time.Now(), UpdatedAt: time.Now()})
			if err != nil {
				t.Fatal(err)
			}
			zero := int64(0)
			b, err := st.SetTaskCostLimit(t.Context(), rec.ID, &zero)
			if err != nil {
				t.Fatal(err)
			}
			if err = st.ConfirmTaskCostStop(t.Context(), b); err != nil {
				t.Fatal(err)
			}
			c := &controllers.SessionsController{Svc: guardedBudgetSessions{blocked: st}, Budgets: &taskbudget.Service{Store: st}}
			r := chi.NewRouter()
			r.Use(c.TaskAgentMutationGuard)
			r.Route("/api/v1", c.Register)
			for _, path := range []string{"/send", "/cost-limit/extra"} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/sessions/"+string(rec.ID)+path, strings.NewReader(body)))
				if w.Code != 409 {
					t.Fatalf("execution path %s escaped hold: %d", path, w.Code)
				}
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/sessions/"+string(rec.ID)+"/cost-limit", strings.NewReader(body)))
			if w.Code != 200 {
				t.Fatalf("recovery blocked: %d %s", w.Code, w.Body.String())
			}
			b, err = st.TaskCostLimit(t.Context(), rec.ID)
			if err != nil || b.Reached || b.StopPending {
				t.Fatalf("hold not released: %+v %v", b, err)
			}
		})
	}
}

func TestTaskCostLimitBusyEditReturnsConflict(t *testing.T) {
	st := &budgetStore{setErr: domain.ErrTaskOperationActive}
	r := chi.NewRouter()
	(&controllers.SessionsController{Budgets: &taskbudget.Service{Store: st}}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/task/cost-limit", strings.NewReader(`{"maxCostUsd":20}`)))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "TASK_OPERATION_ACTIVE") {
		t.Fatalf("busy edit: %d %s", w.Code, w.Body.String())
	}
}

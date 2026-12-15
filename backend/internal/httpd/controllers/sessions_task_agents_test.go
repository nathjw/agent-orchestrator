package controllers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type taskAgentHTTPService struct {
	SessionService
	record  domain.SessionRecord
	readErr error
	action  string
	name    string
}

func (s *taskAgentHTTPService) GetRecord(context.Context, domain.SessionID) (domain.SessionRecord, error) {
	return s.record, s.readErr
}
func (s *taskAgentHTTPService) TaskAgents(context.Context, domain.SessionID) ([]domain.Session, error) {
	return []domain.Session{{SessionRecord: s.record}}, s.readErr
}
func (s *taskAgentHTTPService) ManageTaskAgent(_ context.Context, _ domain.SessionID, action, name string) (domain.Session, error) {
	s.action, s.name = action, name
	return domain.Session{SessionRecord: s.record}, nil
}
func (s *taskAgentHTTPService) TaskAgentTerminalHistory(context.Context, domain.SessionID) (string, error) {
	return "saved terminal history", nil
}

func TestTaskAgentMutationGuardCoversAllSessionCommandsButKeepsHistoryAndManagement(t *testing.T) {
	for _, archived := range []bool{false, true} {
		svc := &taskAgentHTTPService{record: domain.SessionRecord{TaskParentID: "p-1", TaskAgentLocked: !archived, TaskAgentArchived: archived}}
		c := SessionsController{Svc: svc}
		for _, path := range []string{"send", "resume-agent", "restore", "workflow", "workflow/recover", "workflow/deliver", "interface-transition", "chat/turns", "chat/settings", "chat/approvals/decision", "workspace/file", "pr/claim", "reviewer", "auto-review"} {
			t.Run(path+map[bool]string{true: "/archived"}[archived], func(t *testing.T) {
				called := false
				h := c.TaskAgentMutationGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/extra-2/"+path, strings.NewReader("{}")))
				if w.Code != http.StatusConflict || called || !strings.Contains(w.Body.String(), "TASK_AGENT_READ_ONLY") {
					t.Fatalf("write passed lock: %d %s", w.Code, w.Body.String())
				}
			})
		}
		for _, spec := range []struct{ method, path string }{{"GET", "/api/v1/sessions/extra-2/chat"}, {"GET", "/api/v1/sessions/extra-2/task-agent/terminal-history"}, {"PATCH", "/api/v1/sessions/extra-2/task-agent"}, {"POST", "/api/v1/sessions/cleanup"}} {
			called := false
			h := c.TaskAgentMutationGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(spec.method, spec.path, nil))
			if !called {
				t.Fatalf("read/management blocked: %s", spec.path)
			}
		}
	}
}
func TestTaskAgentGuardFailsClosedWhenStateCannotBeRead(t *testing.T) {
	c := SessionsController{Svc: &taskAgentHTTPService{readErr: errors.New("store unavailable")}}
	called := false
	h := c.TaskAgentMutationGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/extra-2/resume-agent", nil))
	if called || w.Code != http.StatusInternalServerError {
		t.Fatalf("unknown admission allowed: %d", w.Code)
	}
}

func TestInputFencesPermitOnlyExactStopAndArchiveActions(t *testing.T) {
	for name, record := range map[string]domain.SessionRecord{
		"locked tab":           {TaskParentID: "lead", TaskAgentLocked: true},
		"archived tab":         {TaskParentID: "lead", TaskAgentArchived: true},
		"archived task":        {Kind: domain.KindWorker, TaskLifecycle: domain.TaskArchived},
		"completed task":       {Kind: domain.KindWorker, TaskLifecycle: domain.TaskCompleted},
		"cancelled queue lead": {Kind: domain.KindWorker, WorkQueueHeld: true},
	} {
		t.Run(name, func(t *testing.T) {
			c := SessionsController{Svc: &taskAgentHTTPService{record: record}}
			for _, tc := range []struct {
				method, path string
				allowed      bool
			}{
				{http.MethodPost, "kill", true},
				{http.MethodPost, "reviews/kill", record.TaskLifecycle == domain.TaskCompleted || record.TaskLifecycle == domain.TaskArchived},
				{http.MethodPut, "reviews/kill", false},
				{http.MethodPost, "reviews/kill/other", false},
				{http.MethodPost, "reviews/restore", false},
				{http.MethodPost, "reviews/trigger", false},
				{http.MethodDelete, "", record.TaskParentID == "" && !record.WorkQueueHeld},
				{http.MethodPost, "archive-completed", record.TaskParentID == "" && record.Kind == domain.KindWorker},
				{http.MethodPost, "exit-agent", true},
				{http.MethodPost, "send", false},
				{http.MethodPost, "resume-agent", record.TaskParentID == "" && !record.WorkQueueHeld},
				{http.MethodPost, "restore", record.TaskParentID == ""},
				{http.MethodPatch, "conversation/settings", false},
				{http.MethodPut, "kill", false},
				{http.MethodPost, "kill/other", false},
				{http.MethodPost, "exit-agent/other", false},
			} {
				called := false
				h := c.TaskAgentMutationGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest(tc.method, "/api/v1/sessions/task/"+tc.path, nil))
				if called != tc.allowed || !tc.allowed && w.Code != http.StatusConflict {
					t.Fatalf("%s %s: dispatched=%v status=%d, want dispatched=%v", tc.method, tc.path, called, w.Code, tc.allowed)
				}
			}
		})
	}
}
func TestTaskAgentManagementAndHistoryRoutes(t *testing.T) {
	svc := &taskAgentHTTPService{record: domain.SessionRecord{ID: "extra-2", TaskParentID: "task-1", DisplayName: "Cross check", TaskAgentLocked: true}}
	router := chi.NewRouter()
	router.Route("/api/v1", (&SessionsController{Svc: svc}).Register)
	for _, spec := range []struct{ method, path, body, want string }{{"GET", "task-1/task-agents", "", "Cross check"}, {"PATCH", "extra-2/task-agent", `{"action":"unlock"}`, "taskParentId"}, {"GET", "extra-2/task-agent/terminal-history", "", "saved terminal history"}} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(spec.method, "/api/v1/sessions/"+spec.path, strings.NewReader(spec.body)))
		if w.Code != 200 || !strings.Contains(w.Body.String(), spec.want) {
			t.Fatalf("%s: %d %s", spec.path, w.Code, w.Body.String())
		}
	}
	if svc.action != "unlock" {
		t.Fatalf("wrong action %q", svc.action)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/api/v1/sessions/extra-2/task-agent", strings.NewReader(`{"action":"resume"}`)))
	if w.Code != 400 {
		t.Fatal("management route admitted execution action")
	}
}

func (s *taskAgentHTTPService) TaskAgentMutationAllowed(context.Context, domain.SessionID) error {
	if s.readErr != nil {
		return s.readErr
	}
	if s.record.ExecutionBlocked() {
		return domain.ErrTaskAgentReadOnly
	}
	return nil
}

func TestCancelledQueueLeadResumeRequiresHumanRequest(t *testing.T) {
	for _, tc := range []struct {
		name, path, actor string
		allow             bool
	}{
		{"desktop or user CLI", "resume-agent", "", true},
		{"scoped agent", "resume-agent", "orchestrator", false},
		{"ordinary input", "send", "", false},
		{"history only", "restore", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &taskAgentHTTPService{record: domain.SessionRecord{ID: "lead", Kind: domain.KindWorker, TaskLifecycle: domain.TaskCompleted, WorkQueueHeld: true, WorkQueueCancelled: true}}
			c := SessionsController{Svc: svc}
			called := false
			h := caller.Middleware(c.TaskAgentMutationGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				if taskworkflow.CancelledLeadReopen(r.Context(), "lead") != (tc.path == "resume-agent") || taskworkflow.CancelledLeadReopen(r.Context(), "other") {
					t.Fatal("wrong cancellation release scope")
				}
			})))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/lead/"+tc.path, nil)
			req.Header.Set(caller.Header, tc.actor)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if called != tc.allow || !called && w.Code != http.StatusConflict {
				t.Fatalf("called=%v status=%d", called, w.Code)
			}
		})
	}
}

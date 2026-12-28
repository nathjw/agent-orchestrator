package controllers

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Keep the real public mutation gate and queue runtime; only controller actions
// are replaced so no provider or host process is launched by this fixture.
type queueResumeSessions struct {
	*sessionsvc.Service
	store          *sqlite.Store
	lead           domain.SessionID
	stops, resumes int
}

func (s *queueResumeSessions) Get(ctx context.Context, id domain.SessionID) (domain.Session, error) {
	rec, _, err := s.store.GetSession(ctx, id)
	return domain.Session{SessionRecord: rec, StatusReadiness: "ready"}, err
}

func (*queueResumeSessions) SpawnOrchestrator(context.Context, domain.ProjectID, bool, domain.SessionMode, domain.PermissionMode) (domain.Session, error) {
	return domain.Session{SessionRecord: domain.SessionRecord{ID: "orchestrator", Activity: domain.Activity{State: domain.ActivityIdle}}, StatusReadiness: "ready"}, nil
}

func (s *queueResumeSessions) ResumeAgent(ctx context.Context, id domain.SessionID) (sessionsvc.ResumeAgentOutcome, error) {
	s.resumes++
	rec, _, err := s.store.GetSession(ctx, id)
	if err != nil {
		return sessionsvc.ResumeAgentOutcome{}, err
	}
	rec.Activity.State = domain.ActivityIdle
	if err := s.store.UpdateSession(ctx, rec); err != nil {
		return sessionsvc.ResumeAgentOutcome{}, err
	}
	return sessionsvc.ResumeAgentOutcome{Session: domain.Session{SessionRecord: rec}}, nil
}

func (s *queueResumeSessions) StopAgents(ctx context.Context, _ sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error) {
	s.stops++
	rows, err := s.store.ListSessions(ctx, "p")
	if err != nil {
		return sessionsvc.StopAgentsResult{}, err
	}
	for _, rec := range rows {
		if rec.ID != s.lead && rec.TaskParentID != s.lead {
			continue
		}
		rec.Activity.State = domain.ActivityExited
		if err := s.store.UpdateSession(ctx, rec); err != nil {
			return sessionsvc.StopAgentsResult{}, err
		}
	}
	return sessionsvc.StopAgentsResult{}, nil
}

func TestWorkQueuePublicResumeWaitsForCapturedOwnerRestoration(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	sessions := &queueResumeSessions{Service: sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st}), store: st}
	runtime := workqueuesvc.SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st})}
	settings := domain.WorkQueueSettings{Mode: domain.SessionModeTUI, AutoMerge: true, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeBypassPermissions}}}
	deps := workqueuesvc.Deps{Store: st, Runtime: runtime, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return settings, nil }}
	svc := workqueuesvc.New(deps)
	queue, err := svc.View(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), "p", workqueuesvc.ItemInput{Title: "Retained task", ClientRequestID: "resume-fence", Prompt: "Retained task", LaneID: queue.Lanes[0].ID}); err != nil {
		t.Fatal(err)
	}
	setRunning := func(running bool) {
		t.Helper()
		q, _, err := st.GetWorkQueue(t.Context(), "p")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := svc.SetRunning(t.Context(), "p", q.Revision, running); err != nil {
			t.Fatal(err)
		}
	}
	setRunning(true)
	item, claimed, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", now)
	if err != nil || !claimed {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, ClientRequestID: "work:" + domain.WorkQueueLeadRequestID(item.ID), Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Activity: domain.Activity{State: domain.ActivityActive}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	sessions.lead = lead.ID
	child, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, TaskParentID: lead.ID, Activity: domain.Activity{State: domain.ActivityActive}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	item.State, item.Phase, item.Outcome, item.LeadSessionID, item.CompletedAt = "completed", "completed", "completed", lead.ID, &now
	if err := sqlitetest.SeedDelivery(t.Context(), st, item); err != nil {
		t.Fatal(err)
	}
	reconcile := func() {
		t.Helper()
		if _, err := svc.Reconcile(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
	setRunning(false)
	reconcile()
	setRunning(true)
	// Replace the queue service without reconciling Start. Public admission must
	// read the retained shutdown proof, not just the newly running queue intent.
	svc = workqueuesvc.New(deps)
	r := chi.NewRouter()
	controller := &SessionsController{Svc: sessions}
	r.Use(controller.TaskAgentMutationGuard)
	r.Route("/api/v1", controller.Register)
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+string(id)+"/resume-agent", nil))
		if w.Code != http.StatusConflict {
			t.Errorf("public resume bypassed captured Stop: %s status=%d body=%s", id, w.Code, w.Body.String())
		}
		if blocked, err := st.TaskAgentInputBlocked(t.Context(), id); err != nil || !blocked {
			t.Error("terminal/manager admission bypassed captured Stop", id, blocked, err)
		}
	}
	setRunning(false)
	reconcile()
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		rec, _, err := st.GetSession(t.Context(), id)
		if err != nil || rec.Activity.State != domain.ActivityExited {
			t.Error("controller survived second Stop", id, rec.Activity.State, err)
		}
	}
	if sessions.resumes != 0 || sessions.stops != 1 {
		t.Error("public restart or repeated shutdown escaped durable fence", sessions.resumes, sessions.stops)
	}
	// The ordinary queue restoration invalidates proof before its first restart,
	// restores both captured owners, and the next Stop must stop them again.
	setRunning(true)
	reconcile()
	if sessions.resumes != 2 {
		t.Fatal("queue-owned restoration stayed fenced", sessions.resumes)
	}
	if err := sessions.TaskAgentMutationAllowed(t.Context(), lead.ID); err != nil {
		t.Fatal("restored lead's ordinary input stayed held", err)
	}
	setRunning(false)
	reconcile()
	if sessions.stops != 2 {
		t.Fatal("restored controllers escaped subsequent Stop", sessions.stops)
	}
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		rec, _, err := st.GetSession(t.Context(), id)
		if err != nil || rec.Activity.State != domain.ActivityExited {
			t.Error("queue-restored controller survived Stop", id, rec.Activity.State, err)
		}
	}
	completed, _, err := st.GetWorkQueueItem(t.Context(), item.ID)
	if err != nil || completed.State != "completed" || completed.Outcome != "completed" || !completed.CompletedAt.Equal(now) {
		t.Error("pause/resume rewrote successful history", completed, err)
	}
}

func TestCancelledQueueLeadWorkflowReopenRequiresHumanRequest(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureWorkQueue(ctx, "p", "lane", now); err != nil {
		t.Fatal(err)
	}
	item, err := st.CreateWorkQueueItem(ctx, domain.WorkQueueItem{
		ID: "cancelled", CreationHash: "hash", ProjectID: "p", LaneID: "lane", Prompt: "Test", CreatedAt: now,
		Settings: domain.WorkQueueSettings{Mode: domain.SessionModeChat, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	lead, err := st.CreateSession(ctx, domain.SessionRecord{
		ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeChat, ClientRequestID: "work:" + domain.WorkQueueLeadRequestID(item.ID),
		Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	item.State, item.Phase, item.Outcome = "completed", "completed", "cancelled"
	item.LeadSessionID, item.CompletedAt, item.CancelRequested = lead.ID, &now, true
	if err := st.UpdateWorkQueueItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	manager := sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: t.TempDir()})
	svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st, Manager: manager})
	c := SessionsController{Svc: svc}
	r := chi.NewRouter()
	r.Use(caller.Middleware, c.TaskAgentMutationGuard)
	r.Route("/api/v1", c.Register)
	task, err := svc.TaskWorkflow(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"command":"reopen","requestId":"reopen-lead","expectedRevision":%d}`, task.Revision)
	for _, tc := range []struct {
		name                    string
		scoped, header, allowed bool
	}{
		{"scoped agent", true, true, false},
		{"scope without header", true, false, false},
		{"session caller", false, true, false},
		{"manual reopen", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+string(lead.ID)+"/workflow", strings.NewReader(body))
			if tc.scoped {
				req = req.WithContext(caller.WithAgentScope(req.Context(), "orchestrator", "p"))
			}
			if tc.header {
				req.Header.Set(caller.Header, "orchestrator")
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if tc.allowed && w.Code != http.StatusOK || !tc.allowed && (w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "TASK_AGENT_READ_ONLY")) {
				t.Errorf("reopen status=%d body=%s", w.Code, w.Body.String())
			}
			got, found, err := st.GetWorkQueueItem(ctx, item.ID)
			if err != nil || !found || got.CancelRequested == tc.allowed || got.Outcome != "cancelled" {
				t.Fatalf("cancelRequested=%v outcome=%q err=%v", got.CancelRequested, got.Outcome, err)
			}
		})
	}
}

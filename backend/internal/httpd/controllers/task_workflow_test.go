package controllers_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

type workflowHTTPService struct {
	*fakeSessionService
	request   taskworkflow.Request
	recovered string
	conflict  bool
	queueHeld bool
}

func (s *workflowHTTPService) GetRecord(_ context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	return domain.SessionRecord{ID: id, Kind: domain.KindWorker, TaskLifecycle: domain.TaskArchived, IsTerminated: true, WorkQueueHeld: s.queueHeld}, nil
}
func (s *workflowHTTPService) TaskAgentMutationAllowed(context.Context, domain.SessionID) error {
	return domain.ErrTaskAgentReadOnly
}
func (s *workflowHTTPService) TaskWorkflow(_ context.Context, id domain.SessionID) (domain.TaskWorkflow, error) {
	return domain.TaskWorkflow{TaskID: id, Lifecycle: domain.TaskOpen, Revision: 12}, nil
}
func (s *workflowHTTPService) ApplyTaskCommand(_ context.Context, req taskworkflow.Request) (domain.TaskWorkflow, error) {
	s.request = req
	if s.conflict {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_CHANGED", "Task changed", nil)
	}
	return domain.TaskWorkflow{TaskID: req.TaskID, Lifecycle: domain.TaskCompleted, Revision: 15}, nil
}
func (s *workflowHTTPService) RecoverTaskOperation(_ context.Context, id domain.SessionID, op string) (domain.TaskWorkflow, error) {
	s.recovered = op
	return domain.TaskWorkflow{TaskID: id, Lifecycle: domain.TaskCompleted}, nil
}
func TestTaskWorkflowHTTPUsesRevisionAndRequestIdentity(t *testing.T) {
	svc := &workflowHTTPService{fakeSessionService: newFakeSessionService()}
	server := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{}))
	defer server.Close()
	body, status, _ := doRequest(t, server, http.MethodGet, "/api/v1/sessions/ao-1/workflow", "")
	if status != 200 || !strings.Contains(string(body), `"revision":12`) {
		t.Fatalf("get %d %s", status, body)
	}
	payload := `{"requestId":"accept-1","command":"complete","reason":"accepted","expectedRevision":12}`
	body, status, _ = doRequest(t, server, http.MethodPost, "/api/v1/sessions/ao-1/workflow", payload)
	if status != 200 || svc.request.TaskID != "ao-1" || svc.request.ExpectedRevision != 12 || svc.request.RequestID != "accept-1" {
		t.Fatalf("command %d %s %+v", status, body, svc.request)
	}
	for _, command := range []string{"hold", "release_hold"} {
		body, status, _ = doRequest(t, server, http.MethodPost, "/api/v1/sessions/ao-1/workflow", `{"requestId":"hold-request","command":"`+command+`","expectedRevision":12}`)
		if status != 200 || string(svc.request.Command) != command || svc.request.ExpectedRevision != 12 {
			t.Fatalf("hold command %s: %d %s %+v", command, status, body, svc.request)
		}
	}
	svc.conflict = true
	body, status, _ = doRequest(t, server, http.MethodPost, "/api/v1/sessions/ao-1/workflow", payload)
	if status != 409 || !strings.Contains(string(body), "TASK_CHANGED") {
		t.Fatalf("conflict %d %s", status, body)
	}
	for _, invalid := range []string{`{}`, `{"requestId":"x","command":"bad","expectedRevision":12}`, `{"requestId":"x","command":"complete","expectedRevision":12}`, `{"requestId":"x","command":"archive","expectedRevision":-1}`} {
		_, status, _ = doRequest(t, server, http.MethodPost, "/api/v1/sessions/ao-1/workflow", invalid)
		if status != 400 {
			t.Fatalf("invalid request accepted: %s status %d", invalid, status)
		}
	}
	_, status, _ = doRequest(t, server, http.MethodPost, "/api/v1/sessions/ao-1/workflow/recover", `{"operationId":"stop-1"}`)
	if status != 200 || svc.recovered != "stop-1" {
		t.Fatalf("recovery %d %s", status, svc.recovered)
	}
}

func TestTaskWorkflowHTTPArchivedRootDeletionReachesHistoryChecks(t *testing.T) {
	svc := &workflowHTTPService{fakeSessionService: newFakeSessionService()}
	server := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{}))
	defer server.Close()
	body, status, _ := doRequest(t, server, http.MethodDelete, "/api/v1/sessions/ao-1", "")
	if status != http.StatusOK || len(svc.deleted) != 1 || svc.deleted[0] != "ao-1" {
		t.Fatalf("archived root deletion blocked: %d %s deleted=%v", status, body, svc.deleted)
	}
	svc.deleteErr = apierr.Conflict("WORKSPACE_NOT_RELEASED", "Worktree is still owned", nil)
	body, status, _ = doRequest(t, server, http.MethodDelete, "/api/v1/sessions/ao-1?cleanup=true", "")
	if status != http.StatusConflict || !strings.Contains(string(body), "WORKSPACE_NOT_RELEASED") {
		t.Fatalf("deletion safety check bypassed: %d %s", status, body)
	}
}

func TestTaskWorkflowHTTPArchivedQueueHeldRootCannotDeleteHistory(t *testing.T) {
	svc := &workflowHTTPService{fakeSessionService: newFakeSessionService(), queueHeld: true}
	server := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{}))
	defer server.Close()
	for _, suffix := range []string{"", "?cleanup=true"} {
		body, status, _ := doRequest(t, server, http.MethodDelete, "/api/v1/sessions/ao-1"+suffix, "")
		if status != http.StatusConflict || !strings.Contains(string(body), "TASK_AGENT_READ_ONLY") || len(svc.deleted) != 0 {
			t.Fatalf("queue hold bypassed: %d %s deleted=%v", status, body, svc.deleted)
		}
	}
}

func (s *workflowHTTPService) DeliverPlanningResult(_ context.Context, id domain.SessionID, input domain.PlanningDelivery) (domain.TaskWorkflow, error) {
	return domain.TaskWorkflow{TaskID: id, Lifecycle: domain.TaskOpen, OutputReady: true, PlanningResults: []domain.PlanningResult{{Summary: input.Summary, References: input.References}}}, nil
}

type planningHTTPService struct{ *workflowHTTPService }

func (*planningHTTPService) TaskAgentMutationAllowed(context.Context, domain.SessionID) error {
	return nil
}
func (*planningHTTPService) GetRecord(_ context.Context, id domain.SessionID) (domain.SessionRecord, error) {
	return domain.SessionRecord{ID: id, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, TaskLifecycle: domain.TaskOpen}, nil
}
func TestPlanningDeliveryHTTPRequiresExplicitReferences(t *testing.T) {
	svc := &planningHTTPService{&workflowHTTPService{fakeSessionService: newFakeSessionService()}}
	router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{})
	for _, body := range []string{`{}`, `{"requestId":"r","expectedRevision":1,"summary":"Still working","references":[]}`, `{"requestId":"r","expectedRevision":1,"summary":"Delivered","references":[{"kind":"file","reference":"random.txt"}]}`, `{"requestId":"r","expectedRevision":1,"summary":"Delivered","references":[{"kind":"response","reference":"message"}]}`} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/ao-1/workflow/deliver", strings.NewReader(body)))
		if strings.Contains(body, `"kind":"response"`) {
			if rr.Code != 200 || !strings.Contains(rr.Body.String(), `"outputReady":true`) {
				t.Fatal(rr.Code, rr.Body.String())
			}
		} else if rr.Code != 400 {
			t.Fatal(rr.Code, rr.Body.String())
		}
	}
}

func (s *workflowHTTPService) SetReviewAutoArchive(_ context.Context, id domain.SessionID, enabled bool, revision int64) (domain.TaskWorkflow, error) {
	if revision != 12 {
		return domain.TaskWorkflow{}, apierr.Conflict("TASK_CHANGED", "Task changed", nil)
	}
	return domain.TaskWorkflow{TaskID: id, Lifecycle: domain.TaskOpen, Revision: 13, ReviewAutoArchiveOnMerge: enabled}, nil
}
func TestReviewSettingsHTTPRevocationUnderHoldAndRevision(t *testing.T) {
	svc := &workflowHTTPService{fakeSessionService: newFakeSessionService(), queueHeld: true}
	server := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{}))
	defer server.Close()
	for _, tc := range []struct {
		payload string
		status  int
	}{
		{`{"expectedRevision":12,"autoArchiveOnMerge":false}`, 200},
		{`{"expectedRevision":12,"autoArchiveOnMerge":true}`, 200},
		{`{"expectedRevision":11,"autoArchiveOnMerge":false}`, 409},
		{`{"expectedRevision":12}`, 400},
		{`{"expectedRevision":0,"autoArchiveOnMerge":false}`, 400},
	} {
		body, status, _ := doRequest(t, server, http.MethodPatch, "/api/v1/sessions/ao-1/workflow/review-settings", tc.payload)
		if status != tc.status {
			t.Fatalf("%s: %d %s", tc.payload, status, body)
		}
		if status == 200 && strings.Contains(tc.payload, "false") && !strings.Contains(string(body), `"reviewAutoArchiveOnMerge":false`) {
			t.Fatalf("revocation lost: %s", body)
		}
	}
}

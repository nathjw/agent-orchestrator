package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

type queueHTTPFake struct {
	WorkQueueService
	project     domain.ProjectID
	id, attempt string
	caller      domain.SessionID
	calls       int
	err         error
}

func (f *queueHTTPFake) Launch(_ context.Context, id, attempt string, caller domain.SessionID) (domain.WorkQueueItem, error) {
	f.id, f.attempt, f.caller = id, attempt, caller
	f.calls++
	return domain.WorkQueueItem{ID: id, Attempt: "private-token", DispatchID: "private-dispatch", CreationHash: "private-hash"}, f.err
}
func (f *queueHTTPFake) Cancel(_ context.Context, p domain.ProjectID, id string, _ int64) error {
	f.project = p
	f.id = id
	f.calls++
	return f.err
}
func TestWorkQueueHTTPFencesInternalStartupAndPreservesEnvelope(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	for _, body := range []string{`{"attempt":"token","callerSessionId":"orch","execute":"shell"}`, strings.Repeat("x", 200000)} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/wq-item/launch", strings.NewReader(body)))
		if w.Code != 400 || f.calls != 0 {
			t.Fatal("invalid launch reached service", w.Code, f.calls)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/wq-item/launch", strings.NewReader(`{"attempt":"token","callerSessionId":"orch"}`)))
	if w.Code != 202 || f.id != "wq-item" || f.attempt != "token" || f.caller != "orch" || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Code, w.Body.String())
	}
	f.err = apierr.Conflict("WORK_QUEUE_LAUNCH_FENCED", "Startup was stopped", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/work-queue/items/wq-item/launch", strings.NewReader(`{"attempt":"token","callerSessionId":"orch"}`)))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "WORK_QUEUE_LAUNCH_FENCED") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestWorkQueueHTTPCancelKeepsProjectScope(t *testing.T) {
	f := &queueHTTPFake{}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: f}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/project/work-queue/items/item/cancel", strings.NewReader(`{"revision":3}`)))
	if w.Code != http.StatusAccepted || f.project != "project" || f.id != "item" {
		t.Fatal(w.Code, f.project, f.id)
	}
}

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
)

type autoMergePolicyStore struct {
	calls    int
	enabled  bool
	revision int64
	err      error
}

func (s *autoMergePolicyStore) TaskAutoMerge(context.Context, domain.SessionID) (domain.TaskAutoMerge, error) {
	return domain.TaskAutoMerge{TaskID: "task", Enabled: s.enabled, Revision: s.revision, Owner: "task", State: "off"}, nil
}
func (s *autoMergePolicyStore) SetTaskAutoMerge(_ context.Context, _ domain.SessionID, enabled bool, revision int64) (domain.TaskAutoMerge, error) {
	s.calls++
	s.enabled = enabled
	s.revision = revision
	return domain.TaskAutoMerge{TaskID: "task", Enabled: enabled}, s.err
}
func TestTaskAutoMergeRequiresExplicitPolicyAndRevision(t *testing.T) {
	for _, body := range []string{`{}`, `{"enabled":null,"revision":0}`, `{"enabled":true}`, `{"enabled":"true","revision":0}`, `{"enabled":true,"revision":-1}`, `{"enabled":true,"revision":0,"unknown":1}`} {
		st := &autoMergePolicyStore{}
		r := chi.NewRouter()
		(&controllers.SessionsController{AutoMerge: st}).Register(r)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/task/auto-merge", strings.NewReader(body)))
		if w.Code != 400 || st.calls != 0 {
			t.Fatalf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
	for _, enabled := range []string{"true", "false"} {
		st := &autoMergePolicyStore{}
		r := chi.NewRouter()
		(&controllers.SessionsController{AutoMerge: st}).Register(r)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/task/auto-merge", strings.NewReader(`{"enabled":`+enabled+`,"revision":3}`)))
		if w.Code != 200 || st.calls != 1 || st.enabled != (enabled == "true") || st.revision != 3 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
}
func TestTaskAutoMergePolicyConflict(t *testing.T) {
	st := &autoMergePolicyStore{err: domain.ErrWorkQueueConflict}
	r := chi.NewRouter()
	(&controllers.SessionsController{AutoMerge: st}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/task/auto-merge", strings.NewReader(`{"enabled":true,"revision":3}`)))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "AUTO_MERGE_CONFLICT") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestTaskAutoMergeCreationPropagatesExplicitOptIn(t *testing.T) {
	svc := newFakeSessionService()
	srv := newSessionTestServer(t, svc)
	for _, enabled := range []string{"true", "false"} {
		body, status, _ := doRequest(t, srv, "POST", "/api/v1/sessions", `{"kind":"worker","harness":"codex","prompt":"fix","autoMerge":`+enabled+`}`)
		if status != http.StatusCreated || svc.lastSpawn.AutoMergeEnabled != (enabled == "true") {
			t.Fatalf("spawn: %d %s", status, body)
		}
		body, status, _ = doRequest(t, srv, "POST", "/api/v1/orchestrators/delegate", `{"projectId":"ao","brief":"fix","agent":"codex","autoMerge":`+enabled+`}`)
		if status != http.StatusAccepted || svc.delegationInput.AutoMergeEnabled != (enabled == "true") {
			t.Fatalf("delegate: %d %s", status, body)
		}
	}
}

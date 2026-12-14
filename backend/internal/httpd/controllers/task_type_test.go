package controllers_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

func TestTaskTypeCreationAPI(t *testing.T) {
	svc := newFakeSessionService()
	srv := newSessionTestServer(t, svc)
	testenv.SetPRReviewWorkflow(t, false)
	for _, path := range []string{"/api/v1/sessions", "/api/v1/orchestrators/delegate"} {
		for _, review := range []string{"", `,"review":{"pr":"7"}`} {
			body, status, _ := doRequest(t, srv, "POST", path, `{"projectId":"ao","kind":"worker","brief":"Review","taskType":"pr_review"`+review+`}`)
			if status != http.StatusBadRequest || !strings.Contains(string(body), "PR Review is temporarily disabled") {
				t.Fatalf("%s: %d %s", path, status, body)
			}
		}
	}
	for _, typ := range []string{"planning", "implementation", "pr_review"} {
		testenv.SetPRReviewWorkflow(t, typ == "pr_review")
		body, status, _ := doRequest(t, srv, "POST", "/api/v1/sessions", `{"kind":"worker","taskType":"`+typ+`"}`)
		if status != http.StatusCreated || string(svc.lastSpawn.TaskType) != typ {
			t.Fatalf("spawn %s: %d %s", typ, status, body)
		}
		body, status, _ = doRequest(t, srv, "POST", "/api/v1/orchestrators/delegate", `{"projectId":"ao","brief":"work","taskType":"`+typ+`"}`)
		if status != http.StatusAccepted || string(svc.delegationInput.TaskType) != typ {
			t.Fatalf("delegate %s: %d %s", typ, status, body)
		}
	}
	for _, extra := range []string{`"taskType":"unknown"`, `"taskType":"planning","autoMerge":true`, `"taskType":"pr_review","autoMerge":true`} {
		for _, path := range []string{"/api/v1/sessions", "/api/v1/orchestrators/delegate"} {
			body, status, _ := doRequest(t, srv, "POST", path, `{"projectId":"ao",`+extra+`}`)
			if status != http.StatusBadRequest || !strings.Contains(string(body), "INVALID_TASK_WORKFLOW") {
				t.Fatalf("invalid settings: %d %s", status, body)
			}
		}
	}
	body, status, _ := doRequest(t, srv, "POST", "/api/v1/sessions", `{"kind":"orchestrator","taskType":"planning"}`)
	if status != http.StatusBadRequest || !strings.Contains(string(body), "INVALID_TASK_WORKFLOW") {
		t.Fatalf("orchestrator type: %d %s", status, body)
	}

}

func TestTaskTypeSetterAPIError(t *testing.T) {
	st := &autoMergePolicyStore{err: domain.ErrTaskTypeIneligible}
	r := chi.NewRouter()
	(&controllers.SessionsController{AutoMerge: st}).Register(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/sessions/task/auto-merge", strings.NewReader(`{"enabled":true,"revision":0}`)))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "TASK_TYPE_INELIGIBLE") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestWorkflowCreationCatalogueAndPayloads(t *testing.T) {
	svc := newFakeSessionService()
	srv := newSessionTestServer(t, svc)
	testenv.SetPRReviewWorkflow(t, false)
	body, status, _ := doRequest(t, srv, "GET", "/api/v1/task-types", "")
	if status != http.StatusOK || strings.Contains(string(body), "pr_review") || !strings.Contains(string(body), `"type":"implementation"`) || !strings.Contains(string(body), `"type":"planning"`) {
		t.Fatal(status, string(body))
	}
	testenv.SetPRReviewWorkflow(t, true)
	body, status, _ = doRequest(t, srv, "GET", "/api/v1/task-types", "")
	if status != http.StatusOK || !strings.Contains(string(body), `"type":"pr_review"`) || !strings.Contains(string(body), `"requestedPrReview":true`) {
		t.Fatal(status, string(body))
	}
	body, status, _ = doRequest(t, srv, "POST", "/api/v1/orchestrators/delegate", `{"projectId":"ao","brief":"Plan migration","taskType":"planning","requestedOutput":"work_proposals"}`)
	if status != http.StatusAccepted || svc.delegationInput.RequestedOutput != "work_proposals" {
		t.Fatal(status, string(body))
	}
	body, status, _ = doRequest(t, srv, "POST", "/api/v1/orchestrators/delegate", `{"projectId":"ao","brief":"Check races","taskType":"pr_review","review":{"pr":"https://github.com/o/r/pull/7","publish":true,"autoArchiveOnMerge":false}}`)
	if status != http.StatusAccepted || svc.delegationInput.Review == nil || svc.delegationInput.Review.AutoArchiveOnMerge == nil || *svc.delegationInput.Review.AutoArchiveOnMerge {
		t.Fatal(status, string(body))
	}
}

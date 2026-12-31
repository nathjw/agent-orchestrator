package agentcli

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type invocationStore struct{ testStore }

func (s invocationStore) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	rec, found, err := s.testStore.GetSession(ctx, id)
	run := domain.AutomationRunID("run")
	rec.AutomationRunID = &run
	rec.AutomationInvocation = id == "worker"
	rec.CreatedAt = time.Unix(1, 0)
	return rec, found, err
}

func TestAutomationInvocationSignedRequests(t *testing.T) {
	b, _ := testBroker(t)
	b.store = invocationStore{}
	startBroker(t, b, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if caller.AgentSession(r.Context()) == "worker" {
			if caller.AgentScopeMatches(r.Context(), "worker", "p") || !caller.AutomationScopeMatches(r.Context(), "worker", "p", time.Unix(1, 0).UTC().Format(time.RFC3339Nano), "run") {
				t.Error("wrong invocation scope")
			}
		}
		w.WriteHeader(204)
	}))
	worker, _ := testTransport(t, b, Principal{SessionID: "worker", ProjectID: "p"}, false)
	normal, _ := testTransport(t, b, Principal{SessionID: "lead", ProjectID: "p"}, false)
	const own = "/api/v1/sessions/worker/artifact-registrations"
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/v1/projects/p/work-queue/raise", "{}"},
		{"GET", "/api/v1/projects/p/work-queue/drafts/id", ""},
		{"PUT", "/api/v1/projects/p/work-queue/drafts/id", `{"transition":"mark-pending","revision":1}`},
		{"DELETE", "/api/v1/projects/p/work-queue/drafts/id?revision=1", ""},
		{"POST", "/api/v1/sessions", `{"projectId":"p"}`},
		{"GET", "/api/v1/sessions/lead/conversation", ""},
		{"POST", "/api/v1/sessions/lead/send", "{}"},
		{"GET", "/api/v1/settings", ""},
		{"GET", "/api/v1/projects/p/work-queue", ""},
	} {
		status, body := doCall(t, worker, tc.method, tc.path, tc.body)
		require.Equal(t, 403, status, tc.path, body)
		status, body = doCall(t, normal, tc.method, tc.path, tc.body)
		require.Equal(t, 204, status, tc.path, body)
	}
	for _, path := range []string{"/api/v1/sessions/worker/pr/claim", "/api/v1/sessions/worker/reviews/trigger", "/api/v1/sessions/worker/task-agent", "/api/v1/sessions/lead/artifact-registrations", own + "?sessionId=lead"} {
		status, _ := doCall(t, worker, "POST", path, `{"paths":["out.txt"]}`)
		require.Equal(t, 403, status, path)
	}
	for _, body := range []string{
		`{"paths":["../lead/private"]}`,
		`{"paths":["out"],"results":[{"sessionId":"lead"}]}`,
		`{"paths":["out"],"projectId":"p"}`,
		`{"paths":["out"],"show":true}`,
		`{"paths":["out"],"show":false,"results":[{"sessionId":"lead"}]}`,
	} {
		status, _ := doCall(t, worker, "POST", own, body)
		require.Equal(t, 403, status, body)
	}
	for _, path := range []string{"/api/v1/guides", "/api/v1/sessions/worker/context"} {
		status, _ := doCall(t, worker, "GET", path, "")
		require.Equal(t, 204, status)
	}
	status, body := doCall(t, worker, "POST", own, `{"paths":["own/out.txt"]}`)
	require.Equal(t, 204, status, body)
	for _, run := range []string{"", "forged"} {
		p := Principal{SessionID: "worker", ProjectID: "p", AutomationRunID: run, Epoch: time.Unix(1, 0).UTC().Format(time.RFC3339Nano)}
		require.Error(t, b.authorize(t.Context(), p, request{Method: "POST", Path: own, Body: []byte(`{"paths":["out"]}`)}))
	}
}

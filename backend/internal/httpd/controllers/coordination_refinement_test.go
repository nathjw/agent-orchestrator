package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

type refinementHTTPFake struct {
	coordinationHTTPFake
	calls    int
	progress coordinationsvc.ProgressInput
	join     coordinationsvc.JoinInput
}

func (f *refinementHTTPFake) Progress(_ context.Context, in coordinationsvc.ProgressInput) (coordinationsvc.ProgressResult, error) {
	f.calls++
	f.progress = in
	return coordinationsvc.ProgressResult{ActivityID: "notice"}, f.err
}
func (f *refinementHTTPFake) Join(_ context.Context, in coordinationsvc.JoinInput) (domain.CoordinationWork, error) {
	f.calls++
	f.join = in
	return f.work, f.err
}
func (f *refinementHTTPFake) Result(context.Context, string) (coordinationsvc.Result, error) {
	f.calls++
	return coordinationsvc.Result{Request: f.work, Text: "Exact result", Source: "chat_turn"}, f.err
}

func TestCoordinationRefinementRoutesAreTypedAndNeverUseExecutionEndpoints(t *testing.T) {
	fake := &refinementHTTPFake{coordinationHTTPFake: coordinationHTTPFake{work: domain.CoordinationWork{ID: "join"}}}
	router := coordinationHTTPRouter(fake)
	for _, tc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{http.MethodPost, "/work-progress", `{"id":"notice","senderSessionId":"child","targetSessionId":"lead","message":"Useful progress"}`, http.StatusCreated, `"wakesAgent":false`},
		{http.MethodPost, "/work-joins", `{"requestId":"join","leadSessionId":"lead","requests":["a","b"],"message":"Synthesize","notificationPolicy":"on-completion"}`, http.StatusAccepted, `"id":"join"`},
		{http.MethodGet, "/work-requests/join/result", "", http.StatusOK, `"text":"Exact result"`},
	} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if response.Code != tc.status || !strings.Contains(response.Body.String(), tc.want) {
			t.Fatal(tc.path, response.Code, response.Body.String())
		}
	}
	if fake.calls != 3 || fake.progress.TargetSessionID != "lead" || len(fake.join.Requests) != 2 {
		t.Fatal(fake)
	}
	for _, route := range []string{"/work-progress", "/work-joins"} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodPost, route, strings.NewReader(`{"unknownHook":"execute"}`)))
		if response.Code != http.StatusBadRequest || fake.calls != 3 {
			t.Fatal("unknown input reached service", response.Code, fake.calls)
		}
	}
}

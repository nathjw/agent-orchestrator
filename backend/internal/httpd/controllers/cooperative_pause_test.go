package controllers

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	coordinationsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

type pauseHTTPFake struct {
	coordinationHTTPFake
	input  coordinationsvc.PauseInput
	action string
	actor  domain.SessionID
}

func (f *pauseHTTPFake) RequestPause(_ context.Context, in coordinationsvc.PauseInput) (domain.CooperativePause, error) {
	f.input = in
	return domain.CooperativePause{ID: in.ID, State: "requested"}, nil
}
func (f *pauseHTTPFake) GetPause(_ context.Context, id string) (domain.CooperativePause, error) {
	return domain.CooperativePause{ID: id, State: "paused"}, nil
}
func (f *pauseHTTPFake) ActOnPause(_ context.Context, id, action string, in coordinationsvc.PauseAction) (domain.CooperativePause, error) {
	f.action = action
	f.actor = in.CallerSessionID
	return domain.CooperativePause{ID: id, State: "acknowledged"}, nil
}

func TestCooperativePauseHTTPProtocolIsStrict(t *testing.T) {
	f := &pauseHTTPFake{}
	router := coordinationHTTPRouter(f)
	for _, test := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/work-pauses", `{"id":"p1","callerSessionId":"caller","targetSessionId":"lead","checkpoint":"Before publish","reason":"Wait"}`, 202},
		{"GET", "/work-pauses/p1", "", 200},
		{"POST", "/work-pauses/p1/ack", `{"callerSessionId":"lead"}`, 202},
		{"POST", "/work-pauses/p1/resume", `{"callerSessionId":"caller","message":"Continue"}`, 202},
		{"POST", "/work-pauses/p1/cancel", `{"callerSessionId":"caller"}`, 202},
		{"POST", "/work-pauses", `{"id":"p1","execute":"injected"}`, 400},
		{"POST", "/work-pauses/p1/ack", `{"callerSessionId":"lead","state":"paused"}`, 400},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)))
		if w.Code != test.status {
			t.Fatalf("%s %s: %d %s", test.method, test.path, w.Code, w.Body.String())
		}
	}
	if f.input.ID != "p1" || f.action != "cancel" || f.actor != "caller" {
		t.Fatal(f)
	}
}

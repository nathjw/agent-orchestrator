package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationControlOperatorOnly(t *testing.T) {
	router := automationTestRouter(&fakeAutomationService{})
	for _, route := range []string{"GET /runs", "GET ?archived=true", "POST /a/run-now", "POST /a/archive", "POST /a/restore", "POST /a/runs/r/stop", "POST /a/runs/r/skip", "POST /a/runs/r/release", "POST /a/runs/r/retry", "PATCH /a"} {
		method, path, _ := strings.Cut(route, " ")
		for _, header := range []bool{false, true} {
			req := httptest.NewRequest(method, "/automations"+path, strings.NewReader(`{"enabled":false}`))
			if header {
				req.Header.Set(caller.Header, "agent")
			} else {
				req = req.WithContext(caller.WithAgentScope(req.Context(), "agent", "p"))
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, 403, w.Code, route)
		}
	}
}

func TestAutomationControlsAndHostFeedHTTP(t *testing.T) {
	now := time.Now().UTC()
	st := sqlitetest.MustOpen(t)
	require.NoError(t, st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	router := automationTestRouter(automation.New(automation.Deps{Store: st, Clock: func() time.Time { return now }}))
	call := func(method, path, body string, status int, out any) string {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, "/automations"+path, strings.NewReader(body)))
		require.Equal(t, status, w.Code, w.Body.String())
		if out != nil {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
		}
		return w.Body.String()
	}
	create := func() string {
		var def AutomationEnvelope
		call("POST", "", `{"projectId":"p","displayName":"Demo","prompt":"before","kind":"worker","rrule":"FREQ=MINUTELY","timezone":"UTC","enabled":false}`, 201, &def)
		return "/" + def.Automation.ID
	}
	a, b := create(), create()
	const first = `{"requestId":"first","expectedRevision":1}`
	var one, two AutomationControlResponse
	accepted := call("POST", a+"/run-now", first, 200, &one)
	require.Equal(t, "manual", one.Run.Source)
	require.JSONEq(t, accepted, call("POST", a+"/run-now", first, 200, nil))
	call("POST", b+"/run-now", first, 409, nil)
	call("POST", a+"/run-now", `{"requestId":"missing"}`, 400, nil)
	call("POST", a+"/run-now", `{"requestId":"stale","expectedRevision":2}`, 409, nil)
	call("POST", b+"/run-now", `{"requestId":"second","expectedRevision":1}`, 200, &two)
	call("GET", "/runs?limit=101", "", 400, nil)
	call("GET", "/runs?cursor=bad", "", 400, nil)
	var page ListAutomationRunsResponse
	call("GET", "/runs?limit=1", "", 200, &page)
	require.Len(t, page.Runs, 1)
	require.Equal(t, two.Run.ID, page.Runs[0].ID)
	require.NotEmpty(t, page.NextCursor)

	path := "/runs/" + one.Run.ID
	const stop = `{"requestId":"stop","expectedRevision":1,"expectedAttempt":0}`
	call("POST", b+path+"/stop", stop, 409, nil)
	var stopped AutomationControlResponse
	call("POST", a+path+"/stop", stop, 200, &stopped)
	require.Equal(t, "cancelled", stopped.Run.Status)
	call("PATCH", a, `{"requestId":"edit","expectedRevision":1,"prompt":"after"}`, 200, nil)
	var retry AutomationControlResponse
	const again = `{"requestId":"retry","expectedRevision":2,"expectedAttempt":0}`
	receipt := call("POST", a+path+"/retry", again, 200, &retry)
	require.Equal(t, one.Run.ID, retry.Run.RetryOf)
	require.Equal(t, []string{"prompt"}, retry.Run.RetryContext.ChangedFields)
	require.EqualValues(t, 2, *retry.Run.Revision)
	// Same timestamps, a status change, new insertion and deletion of the
	// cursor row must not duplicate or hide the older occurrence.
	call("DELETE", b, "", 204, nil)
	var older ListAutomationRunsResponse
	call("GET", "/runs?limit=1&cursor="+page.NextCursor, "", 200, &older)
	require.Len(t, older.Runs, 1)
	require.Equal(t, one.Run.ID, older.Runs[0].ID)
	require.Equal(t, "cancelled", older.Runs[0].Status)
	require.Empty(t, older.NextCursor)
	const arch = `{"requestId":"arch","expectedRevision":2}`
	archived := call("POST", a+"/archive", arch, 200, nil)
	require.JSONEq(t, archived, call("POST", a+"/archive", arch, 200, nil))
	require.JSONEq(t, receipt, call("POST", a+path+"/retry", again, 200, nil))
	call("PATCH", a, `{"enabled":true}`, 409, nil)
	require.JSONEq(t, `{"automations":[]}`, call("GET", "", "", 200, nil))
	var list ListAutomationsResponse
	call("GET", "?archived=true", "", 200, &list)
	require.Len(t, list.Automations, 1)
	require.NotNil(t, list.Automations[0].ArchivedAt)
	var restored AutomationControlResponse
	call("POST", a+"/restore", `{"requestId":"restore","expectedRevision":3}`, 200, &restored)
	require.False(t, restored.Automation.Enabled)
	require.Nil(t, restored.Automation.ArchivedAt)
	var runs ListAutomationRunsResponse
	call("GET", a+"/runs", "", 200, &runs)
	require.Len(t, runs.Runs, 2)
	require.True(t, runs.Runs[0].Held)
	call("PATCH", a, `{"expectedRevision":4,"requestId":"settings","model":"edited"}`, 200, nil)
	var released AutomationControlResponse
	call("POST", a+"/runs/"+retry.Run.ID+"/release", `{"requestId":"release","expectedRevision":5,"expectedAttempt":0}`, 200, &released)
	require.Equal(t, []string{"prompt", "model"}, released.Run.RetryContext.ChangedFields)
	require.Equal(t, one.Run.ID, released.Run.RetryOf)
}

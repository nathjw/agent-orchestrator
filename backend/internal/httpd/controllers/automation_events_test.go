package controllers

import (
	"context"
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

type httpEventReader struct{ calls int }

func (*httpEventReader) Describe() domain.EventSource {
	return domain.EventSource{ID: "fixture", Scope: "host", Fields: []domain.EventField{{Name: "state", Type: "text", Operators: []string{"equals"}}}}
}
func (r *httpEventReader) Poll(_ context.Context, cursor string, _ int) (domain.EventPage, error) {
	r.calls++
	id := "baseline"
	if cursor != "" {
		id = "after"
	}
	return domain.EventPage{NextCursor: "private", Events: []domain.SourceEvent{{ID: id, Fields: map[string]domain.EventValue{"state": {Text: new("closed")}}}}}, nil
}

func TestAutomationEventsHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	reader := &httpEventReader{}
	svc := automation.New(automation.Deps{Store: st, Readers: []automation.EventReader{reader}, Agents: testScheduledAgents{}})
	router := automationTestRouter(svc)
	call := func(method, path, body string, status int, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/automations"+path, strings.NewReader(body))
		if status == 403 {
			req.Header.Set(caller.Header, "agent")
		}
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "private")
		if out != nil {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), out))
		}
	}
	const trigger = `{"kind":"event","source":"fixture","scope":"host","match":"all","filters":[{"field":"state","operator":"equals","value":{"text":"open"}}]}`
	const body = `{"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","displayName":"triage","prompt":"read","kind":"worker","requestId":"create","trigger":` + trigger + `}`
	for _, extra := range []string{`"url":"https://example.test"`, `"useMemories":true`, `"approvalMode":"auto"`, `"harness":"codex"`, `"tools":[]`, `"accountId":"other"`} {
		call("POST", "", strings.Replace(body, `"source"`, extra+`,"source"`, 1), 400, nil)
	}
	call("POST", "", strings.Replace(body, `"trigger"`, `"rrule":"FREQ=DAILY","timezone":"UTC","trigger"`, 1), 400, nil)
	call("POST", "", strings.Replace(body, "fixture", "unknown", 1), 400, nil)
	call("POST", "", strings.Replace(body, `"host"`, `"wrong"`, 1), 400, nil)
	call("GET", "/sources", "", 403, nil)
	call("POST", "", body, 403, nil)
	var created AutomationEnvelope
	call("POST", "", body, 201, &created)
	id := created.Automation.ID
	require.Equal(t, "fixture", created.Automation.Trigger.Source)
	require.True(t, created.Automation.NextRunAt.IsZero())
	now := time.Now().UTC()
	require.NoError(t, svc.Tick(ctx, now))
	pos, _, err := st.AutomationSourcePosition(ctx, "fixture@host")
	require.NoError(t, err)
	var catalog AutomationSourcesResponse
	call("GET", "/sources", "", 200, &catalog)
	require.Equal(t, "text", catalog.Sources[0].Source.Fields[0].Type)
	require.NotNil(t, catalog.Sources[0].Health.SucceededAt)
	const preview = `{"trigger":` + trigger + `,"samples":[{"id":"item","fields":{"state":{"text":"open"}}}]}`
	var result PreviewEventsResponse
	call("POST", "/events/preview", preview, 200, &result)
	require.True(t, result.Decisions[0].Matched)
	call("POST", "/events/preview", strings.Replace(preview, "equals", "contains", 1), 400, nil)
	call("POST", "/events/preview", preview, 403, nil)
	after, _, err := st.AutomationSourcePosition(ctx, "fixture@host")
	require.NoError(t, err)
	require.Equal(t, pos, after)
	require.Equal(t, 1, reader.calls)
	require.NoError(t, svc.Tick(ctx, now))
	var checks AutomationChecksResponse
	path := "/" + id
	call("GET", path+"/checks?limit=1", "", 200, &checks)
	require.Equal(t, "filter", checks.Checks[0].Reason)
	require.NotEmpty(t, checks.NextCursor)
	call("GET", path+"/checks?cursor="+checks.NextCursor, "", 200, &checks)
	require.Equal(t, "baseline", checks.Checks[0].Reason)
	call("GET", path+"/checks", "", 403, nil)
	var runs ListAutomationRunsResponse
	call("GET", path+"/runs", "", 200, &runs)
	require.Empty(t, runs.Runs)
	call("PATCH", path, `{"requestId":"edit","expectedRevision":1,"trigger":{"kind":"timer"},"rrule":"FREQ=DAILY","timezone":"UTC"}`, 200, nil)
	call("PATCH", path, `{"requestId":"back","expectedRevision":2,"trigger":`+trigger+`}`, 200, nil)
	var versions ListAutomationVersionsResponse
	call("GET", path+"/versions", "", 200, &versions)
	require.Len(t, versions.Versions, 3)
	require.Equal(t, versions.Versions[0].Trigger, versions.Versions[2].Trigger)
	require.Nil(t, versions.Versions[1].Trigger)
}

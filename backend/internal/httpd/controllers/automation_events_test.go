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
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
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
	call := automationEventHTTP(t, svc)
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

func automationEventHTTP(t *testing.T, svc *automation.Service) func(string, string, string, int, any) {
	router := automationTestRouter(svc)
	return func(method, path, body string, status int, out any) {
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
}

func TestAutomationTaskCompletionHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	svc := automation.New(automation.Deps{Store: st, Agents: testScheduledAgents{}, ProjectReaders: map[string]func(string) automation.EventReader{
		domain.TaskCompletionSource: func(scope string) automation.EventReader { return automations.TaskCompletions{Scope: scope, Store: st} },
	}})
	call := automationEventHTTP(t, svc)
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "inbox", Path: t.TempDir(), RegisteredAt: now}))
	var catalog AutomationSourcesResponse
	call("GET", "/sources", "", 200, &catalog)
	require.Len(t, catalog.Sources, 2)
	src := catalog.Sources[1].Source
	require.Equal(t, "ao.task.completed@inbox", src.Stream())
	require.Equal(t, "automation.task-completions.read", src.Permission)
	require.Len(t, src.Examples, 3)
	const trigger = `{"kind":"event","source":"ao.task.completed","scope":"inbox","permission":"automation.task-completions.read","match":"any","filters":[{"field":"taskType","operator":"equals","value":{"text":"implementation"}}]}`
	const body = `{"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","displayName":"triage","prompt":"read","kind":"worker","requestId":"create","trigger":` + trigger + `}`
	for _, bad := range []string{strings.Replace(body, src.Permission, "", 1), strings.Replace(body, src.Permission, "project.admin", 1), strings.Replace(body, "inbox", "missing", 1), strings.Replace(body, "taskType", "epoch", 1)} {
		call("POST", "", bad, 400, nil)
	}
	var saved AutomationEnvelope
	call("POST", "", body, 201, &saved)
	require.Empty(t, saved.Automation.ProjectID)
	require.Equal(t, src.Permission, saved.Automation.Trigger.Permission)
	samples := append(src.Examples, domain.SourceEvent{ID: "other", Fields: map[string]domain.EventValue{
		"projectId": {Text: new("other")}, "taskType": {Text: new("implementation")}, "outcome": {Text: new("completed")}, "automationOrigin": {Boolean: new(false)},
	}})
	data, err := json.Marshal(PreviewEventsRequest{Trigger: *saved.Automation.Trigger, Samples: samples})
	require.NoError(t, err)
	var result PreviewEventsResponse
	call("POST", "/events/preview", string(data), 200, &result)
	require.Equal(t, []domain.EventDecision{{Matched: true, Reason: "matched"}, {Reason: "filter"}, {Reason: "origin"}, {Reason: "required"}}, result.Decisions)
	pos, ok, err := st.AutomationSourcePosition(ctx, src.Stream())
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "0", pos.Cursor)
	require.NoError(t, st.CommitAutomationPage(ctx, src, pos, domain.EventPage{NextCursor: "2", Events: src.Examples[1:]}, "", now))
	require.NoError(t, svc.Tick(ctx, now))
	call("GET", "/sources", "", 200, &catalog)
	require.NotNil(t, catalog.Sources[1].Health.SucceededAt)
	var checks AutomationChecksResponse
	call("GET", "/"+saved.Automation.ID+"/checks", "", 200, &checks)
	require.Len(t, checks.Checks, 2)
	require.Equal(t, "origin", checks.Checks[0].Reason)
	require.Equal(t, "filter", checks.Checks[1].Reason)
	require.NotNil(t, checks.Checks[1].Event)
	require.Equal(t, "ao://sessions/inbox/example-2", *checks.Checks[1].Event.Fields["taskLink"].Text)
}

type managedHTTPReader struct {
	httpEventReader
	expired bool
}

func (r *managedHTTPReader) Schedule(_ domain.SourcePosition, _ domain.EventPage, _ error, now time.Time) (*time.Time, string, bool) {
	if r.expired {
		return nil, "history_expired", true
	}
	next := now.Add(time.Minute)
	return &next, "", false
}

func TestAutomationProviderHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	reader := &managedHTTPReader{}
	svc := automation.New(automation.Deps{Store: st, Readers: []automation.EventReader{reader}, Agents: testScheduledAgents{}})
	call := automationEventHTTP(t, svc)
	const body = `{"source":"fixture","scope":"host"}`
	const create = `{"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","displayName":"triage","prompt":"read","kind":"worker","requestId":"create","trigger":{"kind":"event","source":"fixture","scope":"host","match":"all"}}`
	var created AutomationEnvelope
	call("POST", "", create, 201, &created)
	pos, _, err := st.AutomationSourcePosition(ctx, "fixture@host")
	require.NoError(t, err)
	call("POST", "/sources/test", body, 403, nil)
	call("POST", "/sources/test", strings.Replace(body, "host", "other", 1), 400, nil)
	for _, extra := range []string{"url", "token", "account", "permissions", "script", "events"} {
		call("POST", "/sources/test", strings.TrimSuffix(body, "}")+",\""+extra+"\":\"private\"}", 400, nil)
	}
	require.Zero(t, reader.calls)
	var probe domain.SourceHealth
	call("POST", "/sources/test", body, 200, &probe)
	require.NotNil(t, probe.SucceededAt)
	require.Equal(t, 1, reader.calls)
	after, _, err := st.AutomationSourcePosition(ctx, "fixture@host")
	require.NoError(t, err)
	require.Equal(t, pos, after)
	var catalog AutomationSourcesResponse
	call("GET", "/sources", "", 200, &catalog)
	require.Equal(t, domain.SourceHealth{}, catalog.Sources[0].Health)
	var runs ListAutomationRunsResponse
	call("GET", "/"+created.Automation.ID+"/runs", "", 200, &runs)
	require.Empty(t, runs.Runs)
	var checks AutomationChecksResponse
	call("GET", "/"+created.Automation.ID+"/checks", "", 200, &checks)
	require.Empty(t, checks.Checks)
	now := time.Now().UTC()
	require.NoError(t, svc.Tick(ctx, now))
	reader.expired = true
	require.NoError(t, svc.Tick(ctx, now.Add(time.Minute)))
	call("GET", "/sources", "", 200, &catalog)
	health := catalog.Sources[0].Health
	require.True(t, health.ResyncRequired)
	require.Equal(t, now, *health.SucceededAt)
	const resync = `{"source":"fixture","scope":"host","expectedGaps":1}`
	call("POST", "/sources/resync", resync, 403, nil)
	call("POST", "/sources/resync", body, 400, nil)
	call("POST", "/sources/resync", strings.Replace(resync, "1", "2", 1), 409, nil)
	var result domain.SourceHealth
	call("POST", "/sources/resync", resync, 200, &result)
	require.False(t, result.ResyncRequired)
	require.EqualValues(t, 1, result.Gaps)
	call("POST", "/sources/resync", resync, 409, nil)
}

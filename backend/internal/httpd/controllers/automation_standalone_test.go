package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationStandaloneAuthoring(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
	available := true
	svc := automation.New(automation.Deps{Store: st, Clock: func() time.Time { return now }, Agents: testScheduledAgents{available: &available}})
	router := automationTestRouter(svc)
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
	var caps AutomationCapabilitiesResponse
	call("GET", "/capabilities", "", 200, &caps)
	require.True(t, caps.Standalone && caps.RunDetail)
	require.Len(t, caps.Agents, len(domain.AllHarnesses))
	const profile = `"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","rrule":"FREQ=MINUTELY","timezone":"UTC"`
	const body = `{` + profile + `,"displayName":"One","prompt":"hello","kind":"worker","requestId":"create","enabled":false}`
	call("POST", "", body+"{}", 400, nil)
	for _, mode := range []string{"", "auto", "ask", "accept-edits", "bypass-permissions", "unknown"} {
		forged := strings.Replace(profile, "default", mode, 1)
		call("POST", "/preview", "{"+forged+"}", 400, nil)
		call("POST", "", strings.Replace(body, profile, forged, 1), 400, nil)
	}
	call("POST", "/preview", "{"+profile+`,"useMemories":true}`, 400, nil)
	call("POST", "", strings.Replace(body, profile, profile+`,"useMemories":true`, 1), 400, nil)
	req := httptest.NewRequest("POST", "/automations", strings.NewReader(body))
	req.Header.Set(caller.Header, "some-agent")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, 403, w.Code)
	for from, to := range map[string]string{`"accountId":"test"`: `"accountId":"wrong"`, `"demo"`: `"bad"`, `"low"`: `"high"`, `"codex"`: `"claude-code"`, `"worker"`: `"orchestrator"`, `"requestId":"create"`: `"requestId":""`, `"enabled":false`: `"projectId":"p"`, `"prompt":"hello"`: `"mode":"bypass","prompt":"hello"`} {
		call("POST", "", strings.Replace(body, from, to, 1), 400, nil)
	}
	call("POST", "/preview", strings.Replace("{"+profile+"}", "demo", "bad", 1), 400, nil)
	var preview PreviewAutomationResponse
	call("POST", "/preview", "{"+profile+"}", 200, &preview)
	require.Equal(t, automation.WorkerInstructions, preview.WorkerInstructions)
	page, err := svc.List(ctx, domain.AutomationFilter{})
	require.NoError(t, err)
	require.Empty(t, page.Items)
	var created AutomationEnvelope
	first := call("POST", "", body, 201, &created)
	require.Empty(t, created.Automation.ProjectID)
	require.False(t, created.Automation.Enabled)
	require.Equal(t, preview.NextRuns[0], created.Automation.NextRunAt)
	path := "/" + created.Automation.ID
	call("PATCH", path, `{"requestId":"edit","expectedRevision":1,"approvalMode":"auto"}`, 400, nil)
	call("POST", "/preview", `{"automationId":"`+created.Automation.ID+`","approvalMode":""}`, 400, nil)
	var inherited PreviewAutomationResponse
	call("POST", "/preview", `{"automationId":"`+created.Automation.ID+`"}`, 200, &inherited)
	require.Equal(t, automation.WorkerInstructions, inherited.WorkerInstructions)
	now = now.Add(time.Hour)
	require.NoError(t, svc.Reconcile(ctx))
	call("PATCH", path, `{"enabled":true}`, 400, nil)
	call("PATCH", path, `{"expectedRevision":1,"enabled":true}`, 400, nil)
	call("PATCH", path, `{"requestId":"edit","expectedRevision":1,"mode":"agent"}`, 400, nil)
	call("PATCH", path, `{"requestId":"edit","expectedRevision":1,"kind":"orchestrator"}`, 400, nil)
	const resume = `{"requestId":"resume","expectedRevision":1,"enabled":true}`
	var active AutomationEnvelope
	saved := call("PATCH", path, resume, 200, &active)
	require.Equal(t, now.Add(time.Minute), active.Automation.NextRunAt)
	require.Equal(t, int64(2), active.Automation.Revision)
	call("PATCH", path, strings.Replace(resume, "resume", "stale", 1), 409, nil)
	call("PATCH", path, strings.Replace(resume, "true", "false", 1), 409, nil)
	now = now.Add(3 * time.Minute)
	require.NoError(t, svc.Reconcile(ctx))
	_, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	available = false
	call("PATCH", path, `{"requestId":"pause","expectedRevision":2,"enabled":false}`, 200, nil)
	require.JSONEq(t, first, call("POST", "", body, 201, nil))
	require.JSONEq(t, saved, call("PATCH", path, resume, 200, nil))
	call("POST", "", strings.Replace(body, "hello", "different", 1), 409, nil)
	const again = `{"requestId":"again","expectedRevision":3,"enabled":true}`
	call("PATCH", path, again, 400, nil)
	available = true
	now = now.Add(2 * time.Hour)
	require.Contains(t, call("PATCH", path, again, 409, nil), "AUTOMATION_HELD")
	require.NoError(t, svc.Tick(ctx, now))
	var history ListAutomationRunsResponse
	call("GET", path+"/runs", "", 200, &history)
	require.Len(t, history.Runs, 3)
	for _, run := range history.Runs {
		require.True(t, run.Held)
		require.Equal(t, "pending", run.Status)
	}
	var detail AutomationRunDetailResponse
	call("GET", path+"/runs/"+history.Runs[0].ID, "", 200, &detail)
	require.EqualValues(t, 2, detail.Settings.Revision)
	require.Equal(t, "test", detail.Settings.AccountID)
	require.Contains(t, detail.Brief, "hello")
	call("GET", "/wrong/runs/"+history.Runs[0].ID, "", 404, nil)
	for i, run := range history.Runs {
		route := path + "/runs/" + run.ID
		payload := fmt.Sprintf(`{"requestId":"resolve-%d","expectedRevision":3,"expectedAttempt":%d}`, i, run.AttemptCount)
		var result AutomationControlResponse
		if i == 0 {
			call("POST", route+"/release", payload, 200, &result)
			require.EqualValues(t, 2, *result.Run.ReleasedFrom)
			require.EqualValues(t, 3, *result.Run.Revision)
			require.False(t, result.Run.Held)
		} else {
			call("POST", route+"/skip", payload, 400, nil)
			payload = strings.TrimSuffix(payload, "}") + `,"reason":"obsolete"}`
			call("POST", route+"/skip", payload, 200, &result)
			require.Equal(t, "skipped", result.Run.Status)
			require.Equal(t, "obsolete", result.Run.ErrorMessage)
		}
	}
	require.NoError(t, svc.Tick(ctx, now))
	call("PATCH", path, again, 200, &active)
	require.Equal(t, now.Add(time.Minute), active.Automation.NextRunAt)
	require.NoError(t, svc.Reconcile(ctx))
	call("GET", path+"/runs", "", 200, &history)
	require.Len(t, history.Runs, 3)
	call("DELETE", path, "", 409, nil)
}

type testScheduledAgents struct{ available *bool }

func (a testScheduledAgents) AutomationAgent(_ context.Context, _ domain.ProjectID, h domain.AgentHarness) domain.AutomationAgent {
	return domain.AutomationAgent{Harness: h, ApprovalModes: []domain.PermissionMode{domain.PermissionModeDefault}}
}
func (a testScheduledAgents) ValidateAutomationAgent(_ context.Context, r domain.Automation) error {
	if a.available != nil && !*a.available || r.AccountID != "test" || r.Model != "demo" || r.Effort != "low" {
		return apierr.Invalid("INVALID_AUTOMATION_AGENT", "Unavailable", nil)
	}
	return nil
}

func TestAutomationCheckpointControls(t *testing.T) {
	available := true
	svc := automation.New(automation.Deps{Store: sqlitetest.MustOpen(t), Agents: testScheduledAgents{available: &available}})
	router := automationTestRouter(svc)
	call := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(method, "/automations"+path, strings.NewReader(body)))
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	const create = `{"target":"standalone","requestId":"new","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","rrule":"FREQ=MINUTELY","timezone":"UTC","displayName":"Test","prompt":"task","kind":"worker","checkpointName":"cursor.txt"}`
	call("POST", "", strings.Replace(create, "cursor.txt", "../secret.txt", 1), 400)
	var created AutomationEnvelope
	require.NoError(t, json.Unmarshal([]byte(call("POST", "", create, 201)), &created))
	path := "/" + created.Automation.ID
	preview := path + "/checkpoint/cursor.txt"
	require.Contains(t, call("GET", preview, "", 200), `"status":"empty"`)
	call("GET", path+"/checkpoint/report.txt", "", 404)
	req := httptest.NewRequest("GET", "/automations"+preview, nil)
	req.Header.Set(caller.Header, "agent")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, 403, w.Code)
	const reset = `{"requestId":"reset","expectedRevision":1,"expectedGeneration":0}`
	call("POST", path+"/reset-checkpoint", reset, 200)
	call("POST", path+"/reset-checkpoint", strings.Replace(reset, "reset", "again", 1), 409)
	const change = `{"requestId":"edit","expectedRevision":1,"checkpointName":"new.md","confirmCheckpointGeneration":1}`
	call("PATCH", path, strings.Replace(change, `,"confirmCheckpointGeneration":1`, "", 1), 409)
	call("PATCH", path, strings.Replace(change, `Generation":1`, `Generation":0`, 1), 409)
	require.Contains(t, call("PATCH", path, change, 200), `"checkpointGeneration":2`)
	call("GET", preview, "", 404)
	call("PATCH", path, `{"requestId":"prompt","expectedRevision":2,"prompt":"new"}`, 409)
	call("PATCH", path, `{"requestId":"disable","expectedRevision":2,"checkpointName":"","confirmCheckpointGeneration":2}`, 200)
	call("GET", path+"/checkpoint/new.md", "", 404)
	history := call("GET", path+"/versions", "", 200)
	require.Contains(t, history, "cursor.txt")
	require.Contains(t, history, "new.md")
}

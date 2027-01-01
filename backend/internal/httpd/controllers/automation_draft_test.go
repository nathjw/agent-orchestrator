package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

func TestAutomationDraftGrantHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Date(2026, 4, 12, 12, 0, 0, 0, time.UTC)
	for p, lane := range map[string]string{"app.api": "app-lane", "other": "other-lane"} {
		require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: p, Path: t.TempDir(), RegisteredAt: now}))
		require.NoError(t, st.EnsureWorkQueue(ctx, domain.ProjectID(p), lane, now))
	}
	available := true
	svc := automation.New(automation.Deps{HostID: "host", Store: st, Clock: func() time.Time { return now }, Agents: testScheduledAgents{available: &available}})
	router := automationTestRouter(svc)
	call := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, "/automations"+path, strings.NewReader(body))
		if status == 403 {
			req.Header.Set(caller.Header, "agent")
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	require.Contains(t, call("GET", "/capabilities", "", 200), `"draftGrantHostId":"host"`)
	require.Contains(t, call("GET", "/capabilities", "", 200), `"markPending":true`)
	req := httptest.NewRequest("GET", "/automations/capabilities", nil)
	req.Header.Set(caller.Header, "agent")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, 200, w.Code)
	require.NotContains(t, w.Body.String(), "draftGrantHostId")
	require.NotContains(t, w.Body.String(), "markPending")
	const fields = `"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","useMemories":true,"memoryScope":"host","rrule":"FREQ=DAILY;BYHOUR=9;BYMINUTE=0;BYSECOND=0","timezone":"UTC"`
	const grant = `"draftGrant":{"hostId":"host","projectId":"app.api","laneId":"app-lane","expiresAt":"2026-05-01T00:00:00Z","maxDrafts":2,"lead":{"agent":"codex","agentConfig":{"model":"reviewed","permissions":"default"}}}`
	const body = `{` + fields + `,"displayName":"Daily","kind":"worker","prompt":"proposal","requestId":"create",` + grant + `}`
	const preview = `{` + fields + `,` + grant + `}`
	call("POST", "/preview", preview, 403)
	call("POST", "", body, 403)
	for _, bad := range []string{
		strings.Replace(body, `"hostId":"host"`, `"hostId":"wrong"`, 1),
		strings.Replace(body, `"projectId":"app.api",`, "", 1),
		strings.Replace(body, `"laneId":"app-lane"`, `"laneId":"other-lane"`, 1),
		strings.Replace(body, "2026-05", "2026-01", 1),
		strings.Replace(body, `"maxDrafts":2`, `"maxDrafts":11`, 1),
		strings.Replace(body, `"maxDrafts":2`, `"autoMerge":true`, 1),
		strings.Replace(body, `"target":"standalone"`, `"target":"worktree","projectId":"other"`, 1),
	} {
		call("POST", "", bad, 400)
	}
	instructions := call("POST", "/preview", preview, 200)
	require.Contains(t, instructions, "ao work-queue raise --project app.api --lane app-lane")
	require.NotContains(t, instructions, "reviewed")
	var saved AutomationEnvelope
	require.NoError(t, json.Unmarshal([]byte(call("POST", "", body, 201)), &saved))
	a := saved.Automation
	require.NotNil(t, a.DraftGrant)
	require.Empty(t, a.ProjectID)
	require.Equal(t, "host", a.MemoryScope)
	require.Equal(t, "test", a.AccountID)
	require.Equal(t, "default", a.ApprovalMode)
	require.Equal(t, "demo", a.Model)
	const once = `{"requestId":"manual","expectedRevision":1,"markPendingOverride":true}`
	path := "/" + a.ID + "/run-now"
	call("POST", path, once, 403)
	accepted := call("POST", path, once, 200)
	require.Contains(t, accepted, `"markPendingOverride":true`)
	require.JSONEq(t, accepted, call("POST", path, once, 200))
	call("POST", path, strings.Replace(once, "true", "false", 1), 409)
	call("POST", "/"+a.ID+"/archive", strings.Replace(once, "manual", "bad", 1), 400)
	require.NotContains(t, call("GET", "/"+a.ID, "", 200), `"markPending":true`)
	const revoke = `{"expectedRevision":1,"requestId":"remove","revokeDraftGrant":true}`
	call("PATCH", "/"+a.ID, revoke, 403)
	available = false
	require.NotContains(t, call("PATCH", "/"+a.ID, revoke, 200), "draftGrant")
	versions, err := st.ListAutomationVersions(ctx, domain.AutomationID(a.ID), 0, 2)
	require.NoError(t, err)
	require.Nil(t, versions.Items[0].DraftGrant)
	require.Equal(t, a.DraftGrant, versions.Items[1].DraftGrant)
	call("POST", path, `{"requestId":"after","expectedRevision":2,"markPendingOverride":true}`, 400)

	available = true
	renewed := strings.Replace(grant, `"maxDrafts":2`, `"maxDrafts":2,"markPending":true`, 1)
	approved := strings.Replace(strings.Replace(body, grant, renewed, 1), `"create"`, `"approved"`, 1)
	require.NoError(t, json.Unmarshal([]byte(call("POST", "", approved, 201)), &saved))
	require.True(t, saved.Automation.DraftGrant.MarkPending)
	path = "/" + saved.Automation.ID

	base := `{"automationId":"` + saved.Automation.ID + `"`
	const command = "ao work-queue mark-pending"
	var unchanged PreviewAutomationResponse
	require.NoError(t, json.Unmarshal([]byte(call("POST", "/preview", base+`}`, 200)), &unchanged))
	require.Contains(t, unchanged.WorkerInstructions, command)
	require.Contains(t, unchanged.DraftOnlyInstructions, "Leave drafts for human review")
	require.NotContains(t, unchanged.DraftOnlyInstructions, command)

	// Both editors save the preview's anchored RRULE after a Cron conversion.
	now = now.Add(time.Hour)
	var equivalent PreviewAutomationResponse
	require.NoError(t, json.Unmarshal([]byte(call("POST", "/preview", base+`,"cron":"0 9 * * *"}`, 200)), &equivalent))
	require.Equal(t, saved.Automation.RRule, equivalent.RRule)
	require.Equal(t, saved.Automation.Timezone, equivalent.Timezone)
	require.Contains(t, equivalent.WorkerInstructions, command)
	patch, err := json.Marshal(map[string]any{"expectedRevision": 1, "requestId": "equivalent", "rrule": equivalent.RRule})
	require.NoError(t, err)
	var preserved AutomationEnvelope
	require.NoError(t, json.Unmarshal([]byte(call("PATCH", path, string(patch), 200)), &preserved))
	require.Equal(t, saved.Automation.Revision, preserved.Automation.Revision)
	require.True(t, preserved.Automation.DraftGrant.MarkPending)

	changed := base + `,"timezone":"Australia/Brisbane"`
	require.Contains(t, call("POST", "/preview", changed+","+renewed+"}", 200), command)
	changedPreview := call("POST", "/preview", changed+"}", 200)
	require.Contains(t, changedPreview, "ao work-queue raise")
	require.NotContains(t, changedPreview, command)
	var moved PreviewAutomationResponse
	require.NoError(t, json.Unmarshal([]byte(changedPreview), &moved))
	require.Equal(t, unchanged.DraftOnlyInstructions, moved.WorkerInstructions)

	call("POST", path+"/run-now", `{"requestId":"invalid","expectedRevision":1,"markPendingOverride":null}`, 400)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: domain.AutomationID(saved.Automation.ID)})
	require.NoError(t, err)
	require.Zero(t, runs.Total)

	inherited := call("POST", path+"/run-now", `{"requestId":"inherit","expectedRevision":1}`, 200)
	var receipt AutomationControlResponse
	require.NoError(t, json.Unmarshal([]byte(inherited), &receipt))
	require.NotNil(t, receipt.Run)
	require.Nil(t, receipt.Run.MarkPendingOverride)
	rejected := call("POST", path+"/runs/"+receipt.Run.ID+"/retry", `{"requestId":"invalid-retry","expectedRevision":1,"expectedAttempt":0,"markPendingOverride":null}`, 400)
	require.Contains(t, rejected, "INVALID_JSON")
	optOut := call("POST", path+"/run-now", `{"requestId":"out","expectedRevision":1,"markPendingOverride":false}`, 200)
	require.Contains(t, optOut, `"markPendingOverride":false`)
	require.Contains(t, call("GET", path, "", 200), `"markPending":true`)
	edited := call("PATCH", path, `{"expectedRevision":1,"requestId":"replace","timezone":"Australia/Brisbane"}`, 200)
	require.NotContains(t, edited, `"markPending":true`)
	require.Contains(t, edited, `"draftGrant"`)
	reapproved := call("PATCH", path, `{"expectedRevision":2,"requestId":"renew","timezone":"UTC",`+renewed+`}`, 200)
	require.Contains(t, reapproved, `"markPending":true`)
	edited = call("PATCH", path, `{"expectedRevision":3,"requestId":"edit","prompt":"different task"}`, 200)
	require.NotContains(t, edited, `"markPending":true`)
	now = now.Add(30 * 24 * time.Hour)
	call("POST", path+"/run-now", `{"requestId":"expired","expectedRevision":4,"markPendingOverride":true}`, 400)
}

func TestAutomationRetryOriginHTTP(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	reader := automations.RunEvents{Store: st}
	svc := automation.New(automation.Deps{Store: st, Readers: []automation.EventReader{reader}, Agents: testScheduledAgents{}})
	call := automationEventHTTP(t, svc)
	const body = `{"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","displayName":"events","prompt":"read","kind":"worker","requestId":"create","trigger":{"kind":"event","source":"ao.run.created","scope":"host","match":"all"}}`
	var saved AutomationEnvelope
	call("POST", "", body, 201, &saved)
	path := "/" + saved.Automation.ID
	now := time.Now().UTC()
	require.NoError(t, svc.Tick(ctx, now))
	src := reader.Describe()
	pos, found, err := st.AutomationSourcePosition(ctx, src.Stream())
	require.NoError(t, err)
	require.True(t, found)
	page := domain.EventPage{NextCursor: "1", Events: []domain.SourceEvent{{ID: "source", OccurredAt: now, Origin: []domain.AutomationID{"parent"}}}}
	require.NoError(t, st.CommitAutomationPage(ctx, src, pos, page, "", now))
	require.NoError(t, st.MatchAutomationEvents(ctx, now, 1, 10, func(domain.AutomationID, domain.AutomationTrigger, domain.AutomationEvent) (string, domain.AutomationRunID) {
		return "matched", "event-run"
	}))

	var detail AutomationRunDetailResponse
	call("GET", path+"/runs/event-run", "", 200, &detail)
	require.True(t, detail.Run.AutomationOrigin)
	call("POST", path+"/runs/event-run/stop", `{"requestId":"stop","expectedRevision":1,"expectedAttempt":0}`, 200, nil)
	var retry, manual AutomationControlResponse
	call("POST", path+"/runs/event-run/retry", `{"requestId":"retry","expectedRevision":1,"expectedAttempt":0}`, 200, &retry)
	require.True(t, retry.Run.AutomationOrigin)
	call("POST", path+"/run-now", `{"requestId":"manual","expectedRevision":1}`, 200, &manual)
	require.False(t, manual.Run.AutomationOrigin)
}

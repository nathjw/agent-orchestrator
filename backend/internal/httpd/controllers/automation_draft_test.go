package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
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
	const fields = `"target":"standalone","harness":"codex","approvalMode":"default","accountId":"test","model":"demo","effort":"low","useMemories":true,"memoryScope":"host","rrule":"FREQ=MINUTELY","timezone":"UTC"`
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
	const revoke = `{"expectedRevision":1,"requestId":"remove","revokeDraftGrant":true}`
	call("PATCH", "/"+a.ID, revoke, 403)
	available = false
	require.NotContains(t, call("PATCH", "/"+a.ID, revoke, 200), "draftGrant")
	versions, err := st.ListAutomationVersions(ctx, domain.AutomationID(a.ID), 0, 2)
	require.NoError(t, err)
	require.Nil(t, versions.Items[0].DraftGrant)
	require.Equal(t, a.DraftGrant, versions.Items[1].DraftGrant)
}

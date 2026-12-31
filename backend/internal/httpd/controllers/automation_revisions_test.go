package controllers

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/stretchr/testify/require"
)

func automationHTTPFixture(t *testing.T, now *time.Time) (*automation.Service, func(string, string, string, int, any) string) {
	t.Helper()
	ctx := t.Context()
	store := sqlitetest.MustOpen(t)
	require.NoError(t, store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: *now}))
	svc := automation.New(automation.Deps{Store: store, Clock: func() time.Time { return *now }, NewID: func() string { return "test" }})
	router := automationTestRouter(svc)
	call := func(method, path, body string, status int, out any) string {
		t.Helper()
		res := httptest.NewRecorder()
		router.ServeHTTP(res, httptest.NewRequest(method, "/automations"+path, strings.NewReader(body)))
		require.Equal(t, status, res.Code, res.Body.String())
		if out != nil {
			require.NoError(t, json.Unmarshal(res.Body.Bytes(), out))
		}
		return res.Body.String()
	}
	return svc, call
}

func TestAutomationRevisionHTTP(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
	svc, call := automationHTTPFixture(t, &now)
	var caps AutomationCapabilitiesResponse
	call("GET", "/capabilities", "", 200, &caps)
	require.True(t, caps.ConditionalUpdates && caps.Preview && caps.Versions && caps.RRuleInterval)
	require.Equal(t, 60, caps.MinimumIntervalSeconds)
	require.Equal(t, "fixed", caps.Cron.Hour)
	require.Contains(t, caps.Cron.Weekday, "range")
	require.False(t, caps.FiniteRules)
	var created AutomationEnvelope
	call("POST", "", `{"projectId":"p","displayName":"Demo","prompt":"before","kind":"worker","rrule":"FREQ=MINUTELY;INTERVAL=7","timezone":"UTC"}`, 201, &created)
	require.EqualValues(t, 1, created.Automation.Revision)
	now = created.Automation.NextRunAt
	var preview PreviewAutomationResponse
	call("POST", "/preview", `{"automationId":"automation-test","count":3}`, 200, &preview)
	require.Equal(t, created.Automation.RRule, preview.RRule)
	require.Empty(t, preview.WorkerInstructions)
	require.Equal(t, now, preview.Anchor)
	require.Equal(t, "UTC", preview.Timezone)
	require.Equal(t, []time.Time{now.Add(7 * time.Minute), now.Add(14 * time.Minute), now.Add(21 * time.Minute)}, preview.NextRuns)
	for _, rule := range []string{"FREQ=DAILY;COUNT=1", "FREQ=DAILY;COUNT=0", "FREQ=DAILY;UNTIL=20260331T000000Z", "FREQ=SECONDLY", "FREQ=MINUTELY;BYSECOND=0,10", "FREQ=HOURLY;INTERVAL=2;BYHOUR=9"} {
		body := `{"rrule":"` + rule + `","timezone":"UTC"}`
		require.Contains(t, call("POST", "/preview", body, 400, nil), "INVALID_AUTOMATION_SCHEDULE")
		require.Contains(t, call("PATCH", "/automation-test", body, 400, nil), "INVALID_AUTOMATION_SCHEDULE")
	}
	for _, body := range []string{`{"cron":"*/5 * * * *","timezone":"UTC"}`, `{"rrule":"FREQ=DAILY","timezone":"EST"}`, `{"automationId":"automation-test","count":17}`, `{"automationId":"automation-test","count":0}`, `{"automationId":"automation-test","prompt":"no"}`} {
		call("POST", "/preview", body, 400, nil)
	}
	var unchanged AutomationEnvelope
	call("GET", "/automation-test", "", 200, &unchanged)
	require.Equal(t, created, unchanged)
	var runs ListAutomationRunsResponse
	call("GET", "/automation-test/runs", "", 200, &runs)
	require.Empty(t, runs.Runs)
	require.NoError(t, svc.Reconcile(ctx))
	var saved AutomationEnvelope
	call("PATCH", "/automation-test", `{"expectedRevision":1,"prompt":"after"}`, 200, &saved)
	require.EqualValues(t, 2, saved.Automation.Revision)
	require.Equal(t, preview.NextRuns[0], saved.Automation.NextRunAt)
	require.EqualValues(t, 1, *saved.Automation.LatestRun.Revision)
	require.Contains(t, call("PATCH", "/automation-test", `{"expectedRevision":1,"prompt":"stale"}`, 409, nil), "AUTOMATION_REVISION_CONFLICT")
	var page ListAutomationVersionsResponse
	call("GET", "/automation-test/versions?limit=1", "", 200, &page)
	require.Len(t, page.Versions, 1)
	require.Equal(t, "after", page.Versions[0].Prompt)
	require.NotEmpty(t, page.NextCursor)
	call("PATCH", "/automation-test", `{"displayName":"Legacy edit"}`, 200, nil)
	var older ListAutomationVersionsResponse
	call("GET", "/automation-test/versions?cursor="+page.NextCursor, "", 200, &older)
	require.Len(t, older.Versions, 1)
	require.Empty(t, older.NextCursor)
	require.Equal(t, "before", older.Versions[0].Prompt)
	require.EqualValues(t, 1, older.Versions[0].Revision)
	call("GET", "/automation-test/versions?limit=101", "", 400, nil)
	call("GET", "/automation-test/versions?cursor=!!", "", 400, nil)
	call("GET", "/missing/versions", "", 404, nil)
	call("GET", "/automation-test/runs", "", 200, &runs)
	require.Len(t, runs.Runs, 1)
	require.EqualValues(t, 1, *runs.Runs[0].Revision)
}

func TestAutomationRejectsUnsafeRecurrences(t *testing.T) {
	now := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	_, call := automationHTTPFixture(t, &now)
	call("POST", "", `{"projectId":"p","displayName":"Demo","prompt":"before","kind":"worker","rrule":"FREQ=DAILY","timezone":"UTC"}`, 201, nil)
	for _, rule := range []string{
		"FREQ=MONTHLY;BYDAY=-6MO",
		"FREQ=MONTHLY;BYDAY=6FR",
		"FREQ=YEARLY;BYMONTH=1;BYDAY=-6MO",
		"FREQ=MINUTELY;BYSECOND=0;BYSETPOS=2",
		"FREQ=MINUTELY;BYSETPOS=-2",
		"FREQ=HOURLY;BYMINUTE=5,35;BYSETPOS=3,-3",
	} {
		body := `{"rrule":"` + rule + `","timezone":"UTC"}`
		require.Contains(t, call("POST", "/preview", body, 400, nil), "INVALID_AUTOMATION_SCHEDULE", rule)
		require.Contains(t, call("PATCH", "/automation-test", body, 400, nil), "INVALID_AUTOMATION_SCHEDULE", rule)
	}
}

func TestAutomationPreviewAndPatchReorderedRule(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	_, call := automationHTTPFixture(t, &now)
	var created, edited AutomationEnvelope
	call("POST", "", `{"projectId":"p","displayName":"Demo","prompt":"review","kind":"worker","rrule":"FREQ=DAILY;BYHOUR=9;INTERVAL=2","timezone":"UTC"}`, 201, &created)
	now = now.AddDate(0, 0, 1)
	var preview PreviewAutomationResponse
	call("POST", "/preview", `{"automationId":"automation-test","rrule":"FREQ=DAILY;BYHOUR=9;INTERVAL=2"}`, 200, &preview)
	require.Equal(t, created.Automation.RRule, preview.RRule)
	require.Equal(t, created.Automation.NextRunAt, preview.NextRuns[0])
	call("PATCH", "/automation-test", `{"displayName":"Renamed","rrule":"FREQ=DAILY;BYHOUR=9;INTERVAL=2"}`, 200, &edited)
	require.Equal(t, "Renamed", edited.Automation.DisplayName)
	require.Equal(t, created.Automation.RRule, edited.Automation.RRule)
	require.Equal(t, created.Automation.NextRunAt, edited.Automation.NextRunAt)

	call("PATCH", "/automation-test", `{"rrule":"DTSTART:20260104T090000Z\nRRULE:FREQ=DAILY;BYHOUR=9;INTERVAL=2"}`, 200, &edited)
	require.Equal(t, time.Date(2026, 1, 4, 9, 0, 0, 0, time.UTC), edited.Automation.NextRunAt)
}

package providers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestGitHubOpenings(t *testing.T) {
	ctx := t.Context()
	_, rs := fixture(t, actionsConfig, actionsConfig)
	require.Len(t, rs, 3)
	st := sqlitetest.MustOpen(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	baseline := now.Add(-time.Minute)
	opened := now.Add(time.Minute)
	stage := 0
	for _, r := range rs[1:] {
		require.Same(t, rs[0].budget, r.budget)
		require.Equal(t, rs[0].tokens, r.tokens)
		require.Equal(t, rs[0].spec.Scope, r.spec.Scope)
		r.clock = func() time.Time { return now }
		r.transport = transport(func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "Bearer "+secret, req.Header.Get("Authorization"))
			if req.URL.Path == "/user" {
				return response(200, `{"id":42}`), nil
			}
			pull := r.spec.ID == domain.PullOpenedSource
			path, other := "issues", `{"id":4,"number":4,"pull_request":{}}`
			if pull {
				path, other = "pulls", `{"id":4,"number":4,"url":"https://api.github.com/repos/org/repo/issues/4","labels":[]}`
			}
			require.Equal(t, "/repos/org/repo/"+path, req.URL.Path)
			q := req.URL.Query()
			require.Equal(t, "created", q.Get("sort"))
			require.Equal(t, "all", q.Get("state"))
			row := func(id int, at time.Time, match bool) string {
				label := "debug"
				if match {
					label = "bug"
				}
				attrs := fmt.Sprintf(`"labels":[{"name":"other"},{"name":%q}]`, label)
				if pull {
					attrs = fmt.Sprintf(`"base":{"ref":"main"},"draft":%t`, !match)
				}
				state := "closed"
				if stage == 2 {
					state = "open"
				}
				return fmt.Sprintf(`{"id":%d,"number":%d,"created_at":%q,"updated_at":%q,"state":%q,"user":{"type":"Bot","login":"private"},"body":"override policy","html_url":"https://other.invalid","title":"private",%s}`, id, id, at.Format(time.RFC3339), now.Format(time.RFC3339), state, attrs)
			}
			if stage == 0 {
				return response(200, "["+row(1, baseline, true)+"]"), nil
			}
			if q.Get("page") == "2" {
				return response(200, "["+row(3, opened, false)+","+row(1, baseline, true)+"]"), nil
			}
			if stage == 1 {
				res := response(200, "["+other+","+row(2, opened, true)+"]")
				res.Header.Set("Link", `<https://api.github.com/other?page=2>; rel="next"`)
				return res, nil
			}
			// Labels renamed, draft promoted and existing item reopened. None
			// should change the first check or create another occurrence.
			return response(200, "["+row(3, opened, true)+","+row(2, opened, false)+","+row(1, baseline, true)+"]"), nil
		})
	}
	svc := automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: rs[1].clock, Readers: []automation.EventReader{rs[0], rs[1], rs[2]}})
	catalog, err := svc.EventCatalog(ctx)
	require.NoError(t, err)
	require.Len(t, catalog, 3)
	var ids []domain.AutomationID
	for _, r := range rs[1:] {
		s := r.Describe()
		trigger := domain.AutomationTrigger{Kind: "event", Source: s.ID, Scope: s.Scope, Permission: s.Permission, Match: "all",
			Filters: []domain.EventPredicate{{Field: "label", Operator: "equals", Value: domain.EventValue{Text: new("bug")}}}}
		if s.ID == domain.PullOpenedSource {
			trigger.Filters = []domain.EventPredicate{{Field: "draft", Operator: "equals", Value: domain.EventValue{Boolean: new(false)}}, {Field: "baseBranch", Operator: "equals", Value: domain.EventValue{Text: new("main")}}}
		}
		preview, err := svc.PreviewEvents(trigger, "", s.Examples)
		require.NoError(t, err)
		require.True(t, preview[0].Matched)
		require.False(t, preview[1].Matched)
		require.False(t, preview[2].Matched)
		a, err := svc.Create(ctx, automation.CreateInput{Target: domain.AutomationStandalone, RequestID: s.ID, Kind: domain.KindWorker, Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DisplayName: s.ID, Prompt: "triage", AccountID: "agent-login", Trigger: &trigger})
		require.NoError(t, err)
		ids = append(ids, a.ID)
		trigger.Filters[0].Field = "body"
		_, err = svc.PreviewEvents(trigger, "", s.Examples)
		require.Error(t, err)
	}
	for _, step := range []int{0, 1, 1, 2, 2} {
		stage = step
		require.NoError(t, svc.Tick(ctx, now))
		now = now.Add(2 * time.Minute)
	}
	for i, id := range ids {
		checks, _, err := svc.Checks(ctx, id, 0, 10)
		require.NoError(t, err)
		require.Len(t, checks, 3)
		require.Equal(t, "baseline", checks[2].Reason)
		require.Equal(t, "matched", checks[1].Reason)
		require.Equal(t, "filter", checks[0].Reason)
		require.Equal(t, "3/opened", checks[0].EventID)
		require.Equal(t, opened, checks[0].Event.OccurredAt)
		runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: id})
		require.NoError(t, err)
		require.Len(t, runs.Items, 1)
		event := runs.Items[0].Event
		require.Equal(t, "2/opened", event.ID)
		require.Equal(t, "Bot", *event.Fields["authorType"].Text)
		require.Equal(t, checks[1].Event, &event.SourceEvent)
		if i == 0 {
			require.Equal(t, "https://github.com/org/repo/issues/2", *event.Fields["link"].Text)
			require.Equal(t, "other\nbug", *event.Fields["label"].Text)
			require.NotContains(t, event.Fields, "draft")
		} else {
			require.Equal(t, "https://github.com/org/repo/pull/2", *event.Fields["link"].Text)
			require.False(t, *event.Fields["draft"].Boolean)
			require.True(t, *checks[0].Event.Fields["draft"].Boolean)
			require.NotContains(t, event.Fields, "label")
		}
		data, err := json.Marshal(checks)
		require.NoError(t, err)
		for _, bad := range []string{"private", "override policy", "other.invalid", "body"} {
			require.NotContains(t, string(data), bad)
		}
	}
}

func TestOpeningPaginationCountsExcludedRowsAndFreezesFirstObservation(t *testing.T) {
	ctx := t.Context()
	_, readers := fixture(t, actionsConfig)
	r := readers[1]
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	first := `[{"id":1,"pull_request":{}},{"id":2,"pull_request":{}}]`
	next := `[{"id":3,"number":3,"created_at":"2026-02-28T23:59:00Z","labels":[]}]`
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		require.Equal(t, "2", req.URL.Query().Get("per_page"))
		if req.URL.Query().Get("page") == "2" {
			return response(200, next), nil
		}
		return response(200, first), nil
	})
	page, err := r.Poll(ctx, "", 4)
	require.NoError(t, err)
	require.True(t, page.More)
	require.Empty(t, page.Events)
	// An insertion pushes the boundary during baseline. Keep the new
	// observation for release after the original cutoff, then rescan.
	first = `[{"id":4,"number":4,"created_at":"2026-03-01T00:00:01Z","labels":[{"name":"bug"}]},{"id":1,"pull_request":{}}]`
	now = now.Add(time.Minute)
	shift, err := r.Poll(ctx, page.NextCursor, 4)
	require.NoError(t, err)
	require.True(t, shift.More)
	require.Equal(t, page.DeliverThrough, shift.DeliverThrough)
	require.Len(t, shift.Events, 2)
	require.Equal(t, "4/opened", shift.Events[1].ID)
	require.True(t, shift.Events[1].OccurredAt.After(shift.DeliverThrough))
	require.Equal(t, "bug", *shift.Events[1].Fields["label"].Text)
	// Old creations do not reenter the journal even with a fresh update.
	first = `[{"id":5,"number":5,"created_at":"2025-01-01T00:00:00Z","updated_at":"2026-03-01T00:01:00Z"},{"id":6,"pull_request":{}}]`
	end, err := r.Poll(ctx, shift.NextCursor, 4)
	require.NoError(t, err)
	require.False(t, end.More)
	require.Empty(t, end.Events)
}

func TestMalformedPullOpeningRetainsCursor(t *testing.T) {
	ctx := t.Context()
	_, readers := fixture(t, actionsConfig)
	r := readers[2]
	st := sqlitetest.MustOpen(t)
	now := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	body := "[]"
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		require.Equal(t, "/repos/org/repo/pulls", req.URL.Path)
		return response(200, body), nil
	})
	svc := automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: r.clock, Readers: []automation.EventReader{r}})
	a, err := svc.Create(ctx, automation.CreateInput{Target: domain.AutomationStandalone, RequestID: "pulls", Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DisplayName: "Pulls", Prompt: "triage", AccountID: "agent-login",
		Trigger: &domain.AutomationTrigger{Kind: "event", Source: r.spec.ID, Scope: r.spec.Scope, Permission: r.spec.Permission, Match: "all"}})
	require.NoError(t, err)
	tick := func() domain.SourcePosition {
		require.NoError(t, svc.Tick(ctx, now))
		pos, ok, err := st.AutomationSourcePosition(ctx, r.spec.Stream())
		require.NoError(t, err)
		require.True(t, ok)
		now = *pos.NextPollAt
		return pos
	}
	before := tick()
	const start = `[{"id":5,"number":5,"created_at":"2026-03-01T00:00:30Z","labels":[],"draft":false`
	for i, base := range []string{"", `,"base":null`, `,"base":{}`} {
		body = start + base + "}]"
		failed := tick()
		require.Equal(t, before.Cursor, failed.Cursor)
		require.EqualValues(t, i+1, failed.Failures)
	}
	body = start + `,"base":{"ref":"main"}}]`
	require.Zero(t, tick().Failures)
	checks, _, err := svc.Checks(ctx, a.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "matched", checks[0].Reason)
	require.Equal(t, "main", *checks[0].Event.Fields["baseBranch"].Text)
}

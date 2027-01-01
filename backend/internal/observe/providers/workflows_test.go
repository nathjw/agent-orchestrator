package providers

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

const actionsConfig = `{"provider":"github-actions","account":42,"credential":"private-ref","resource":"Org/Repo"}`

func TestWorkflowReaderRestartAndMatching(t *testing.T) {
	ctx := t.Context()
	dir, readers := fixture(t, actionsConfig, config)
	require.Same(t, readers[0].budget, readers[1].budget)
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, st.Close()) }()
	data, err := os.ReadFile("testdata/actions.json")
	require.NoError(t, err)
	var pages map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &pages))
	base := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	now := base
	discovery, stage := "workflows", "baseline"
	var requests []string
	fake := transport(func(req *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodGet, req.Method)
		require.Equal(t, "api.github.com", req.URL.Host)
		require.Equal(t, "Bearer "+secret, req.Header.Get("Authorization"))
		require.Equal(t, "application/vnd.github+json", req.Header.Get("Accept"))
		q := req.URL.Query()
		key := ""
		more := false
		switch req.URL.Path {
		case "/user":
			return response(200, `{"id":42}`), nil
		case "/user/repos":
			key, more = "repositories", true
			if q.Get("page") == "2" {
				key, more = "repositories2", false
			}
		case "/repos/org/repo":
			return response(200, `{"id":9,"full_name":"Org/Repo","description":"private-fixture-token"}`), nil
		case "/repos/org/repo/actions/workflows":
			key, more = discovery, true
			if q.Get("page") == "2" {
				key, more = "other", false
			}
		case "/repos/org/repo/actions/workflows/77/runs":
			key = stage
			if stage == "first" {
				more = true
				if q.Get("page") == "2" {
					key, more = "second", false
				}
			}
			if stage == "late" {
				require.Equal(t, "2026-01-02T00:01:00Z..2026-02-01T02:00:00Z", q.Get("created"))
			}
			requests = append(requests, key)
		default:
			t.Fatalf("unexpected request %s", req.URL)
		}
		res := response(200, string(pages[key]))
		if more {
			res.Header.Set("Link", `<https://api.github.com/untrusted?page=99>; rel="next"`)
		}
		return res, nil
	})
	start := func(r *Reader) *automation.Service {
		r.clock = func() time.Time { return now }
		r.transport = fake
		return automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: r.clock, Readers: []automation.EventReader{r}})
	}
	svc := start(readers[0])
	parent := readers[0].Describe()
	require.True(t, parent.DiscoverWorkflows)
	repos, err := svc.DiscoverWorkflows(ctx, parent.Scope, "repositories", 1)
	require.NoError(t, err)
	require.Empty(t, repos.Repositories)
	require.Equal(t, 2, repos.NextPage)
	repos, err = svc.DiscoverWorkflows(ctx, parent.Scope, "repositories", repos.NextPage)
	require.NoError(t, err)
	require.Equal(t, []domain.WorkflowRepository{{ID: "9", Name: "org/repo", Scope: parent.Scope}}, repos.Repositories)
	list, err := svc.DiscoverWorkflows(ctx, parent.Scope, "workflows", 1)
	require.NoError(t, err)
	require.NotNil(t, list.Health.SucceededAt)
	require.Equal(t, "org/repo", list.Repository)
	require.Equal(t, "9", list.RepositoryID)
	require.Equal(t, 2, list.NextPage)
	require.Len(t, list.Workflows, 1)
	wf := list.Workflows[0]
	require.Equal(t, "77", wf.ID)
	require.Equal(t, "Build", wf.Name)
	require.Equal(t, ".github/workflows/build.yml", wf.Path)
	other, err := svc.DiscoverWorkflows(ctx, parent.Scope, "workflows", list.NextPage)
	require.NoError(t, err)
	require.Equal(t, "[redacted]", other.Workflows[0].Name)
	require.Equal(t, "[redacted]", other.Workflows[0].Path)
	discovery = "renamed"
	renamed, err := svc.DiscoverWorkflows(ctx, parent.Scope, "workflows", 1)
	require.NoError(t, err)
	require.Equal(t, wf.Scope, renamed.Workflows[0].Scope)
	require.Equal(t, "Package", renamed.Workflows[0].Name)
	require.Equal(t, ".github/workflows/package.yml", renamed.Workflows[0].Path)
	trigger := &domain.AutomationTrigger{Kind: "event", Source: parent.ID, Scope: wf.Scope, Permission: parent.Permission, Match: "all"}
	for k, v := range map[string]string{"branch": "main", "conclusion": "failure", "event": "push"} {
		trigger.Filters = append(trigger.Filters, domain.EventPredicate{Field: k, Operator: "equals", Value: domain.EventValue{Text: &v}})
	}
	a, err := svc.Create(ctx, automation.CreateInput{Target: domain.AutomationStandalone, RequestID: "ci", Kind: domain.KindWorker, Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DisplayName: "CI", Prompt: "triage", AccountID: "agent-login", Trigger: trigger})
	require.NoError(t, err)
	tick := func(at time.Time) domain.SourcePosition {
		now = at
		require.NoError(t, svc.Tick(ctx, now))
		pos, ok, err := st.AutomationSourcePosition(ctx, parent.ID+"@"+wf.Scope)
		require.NoError(t, err)
		require.True(t, ok)
		require.Zero(t, pos.Failures)
		require.NotContains(t, pos.Cursor, secret)
		return pos
	}
	restart := func() {
		require.NoError(t, st.Close())
		st, err = sqlite.OpenPreMigrated(dir)
		require.NoError(t, err)
		rs, err := Load(ctx, dir, "host-one", st)
		require.NoError(t, err)
		svc = start(rs[0])
	}
	require.False(t, tick(base).More)
	stage = "first"
	pos := tick(base.Add(time.Hour))
	require.True(t, pos.More)
	restart()
	require.False(t, tick(*pos.NextPollAt).More)
	restart()
	stage = "late"
	tick(base.Add(2 * time.Hour))
	stage = "rerun"
	tick(base.Add(3 * time.Hour))
	restart()
	tick(base.Add(4 * time.Hour))
	require.Equal(t, []string{"baseline", "first", "second", "first", "late", "rerun", "rerun"}, requests)
	checks, _, err := svc.Checks(ctx, a.ID, 0, 20)
	require.NoError(t, err)
	require.Len(t, checks, 9)
	for _, check := range checks {
		require.NotNil(t, check.Event)
		if check.EventID == "107/1" {
			require.Equal(t, "[redacted]", *check.Event.Fields["branch"].Text)
		}
	}
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	var ids []string
	for _, run := range runs.Items {
		ids = append(ids, run.Event.ID)
		if run.Event.ID == "106/1" {
			f := run.Event.Fields
			require.Equal(t, "https://github.com/org/repo/actions/runs/106/attempts/1", *f["runLink"].Text)
			require.Equal(t, "0123456789abcdef0123456789abcdef01234567", *f["headSha"].Text)
			require.Equal(t, "2026-02-01T00:45:00Z", *f["updatedAt"].Text)
			require.Equal(t, base.Add(45*time.Minute), run.Event.OccurredAt)
		}
	}
	require.ElementsMatch(t, []string{"106/1", "108/1", "101/1", "108/2"}, ids)
	catalog, err := svc.EventCatalog(ctx)
	require.NoError(t, err)
	require.Len(t, catalog, 2)
	require.Equal(t, wf.Scope, catalog[1].Source.Scope)
	require.NotNil(t, catalog[1].Health.SucceededAt)
	public, err := json.Marshal([]any{catalog, runs, checks, list, other})
	require.NoError(t, err)
	for _, value := range []string{secret, "private-ref", "evil.invalid", "actor", "logs_url", "display_title"} {
		require.NotContains(t, string(public), value)
	}
	now = now.Add(history + time.Hour)
	require.NoError(t, svc.Tick(ctx, now))
	catalog, err = svc.EventCatalog(ctx)
	require.NoError(t, err)
	require.True(t, catalog[1].Health.ResyncRequired)
}

func TestWorkflowSearchLimitAndCoverage(t *testing.T) {
	_, rs := fixture(t, actionsConfig)
	r := rs[0].SelectWorkflow("77").(*Reader)
	now := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	var intervals []string
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		intervals = append(intervals, req.URL.Query().Get("created"))
		if len(intervals) == 1 {
			return response(200, `{"total_count":1000,"workflow_runs":[]}`), nil
		}
		return response(200, `{"total_count":0,"workflow_runs":[]}`), nil
	})
	raw := ""
	for i := range 3 {
		p, err := r.Poll(t.Context(), raw, 50)
		require.NoError(t, err)
		require.Equal(t, i < 2, p.More)
		raw = p.NextCursor
		now = now.Add(time.Minute)
	}
	lo, hi, _ := strings.Cut(intervals[0], "..")
	start, mid, _ := strings.Cut(intervals[1], "..")
	next, end, _ := strings.Cut(intervals[2], "..")
	require.Equal(t, lo, start)
	require.Equal(t, hi, end)
	at, err := time.Parse(time.RFC3339, mid)
	require.NoError(t, err)
	require.Equal(t, at.Add(time.Second).Format(time.RFC3339), next)
	require.ErrorIs(t, (&workflowWindow{Start: now, End: now}).split(), errExpired)
}

package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Stop at the durable queue. No agent, harness or provider login is needed.
type journal struct{ *sqlite.Store }

func (journal) ClaimNextAutomationRun(context.Context, time.Time, time.Time) (domain.AutomationRun, bool, error) {
	return domain.AutomationRun{}, false, nil
}
func (journal) AutomationAgent(_ context.Context, _ domain.ProjectID, h domain.AgentHarness) domain.AutomationAgent {
	return domain.AutomationAgent{Harness: h, ApprovalModes: []domain.PermissionMode{domain.PermissionModeDefault}}
}
func (journal) ValidateAutomationAgent(context.Context, domain.Automation) error { return nil }

func TestProviderSchedulerFanOutLatePageRestartAndResync(t *testing.T) {
	ctx := t.Context()
	dir, readers := fixture(t, config, config)
	require.Len(t, readers, 1)
	spec := readers[0].Describe()
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	base := time.Unix(1700000000, 0).UTC()
	now := base
	row := func(id int, at time.Time) string {
		return fmt.Sprintf(`{"id":%d,"number":%d,"state":"open","updated_at":%q,"title":%q,"permissions":{"admin":true},"origin":["untrusted"]}`, id, id, at.Format(time.RFC3339), secret)
	}
	old := row(1, base.Add(-time.Minute))
	fresh := row(2, base.Add(time.Minute))
	late := row(3, base.Add(-2*time.Minute))
	var pages []string
	since := base.Add(-overlap).Format(time.RFC3339)
	fake := transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		require.Equal(t, "/repos/org/repo/issues", req.URL.Path)
		q := req.URL.Query()
		pages = append(pages, q.Get("page"))
		if len(pages) <= 5 {
			require.Equal(t, since, q.Get("since"))
		}
		switch len(pages) {
		case 1:
			return response(200, "["+old+"]"), nil
		case 2, 5:
			res := response(200, "["+strings.Repeat(`{"pull_request":{}},`, 49)+fresh+"]")
			res.Header.Set("Link", `<https://other.invalid/?page=99>; rel="next"`)
			return res, nil
		case 3:
			return response(500, secret), nil
		case 4:
			return response(200, "["+old+","+late+"]"), nil
		case 6:
			require.Equal(t, base.Add(2*time.Minute-overlap).Format(time.RFC3339), q.Get("since"))
			return response(200, "["+fresh+","+late+"]"), nil
		default:
			return response(200, "["+row(4, now)+"]"), nil
		}
	})
	start := func(r *Reader) *automation.Service {
		r.clock = func() time.Time { return now }
		r.transport = fake
		return automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: r.clock, Readers: []automation.EventReader{r}})
	}
	svc := start(readers[0])
	a, b := subscribe(t, svc, readers[0], "first"), subscribe(t, svc, readers[0], "second")
	tick := func(at time.Time) {
		now = at
		require.NoError(t, svc.Tick(ctx, now))
	}
	position := func() domain.SourcePosition {
		pos, ok, err := st.AutomationSourcePosition(ctx, spec.Stream())
		require.NoError(t, err)
		require.True(t, ok)
		require.NotContains(t, pos.Cursor, secret)
		return pos
	}
	tick(base)
	tick(base.Add(2 * time.Minute))
	pos := position()
	require.True(t, pos.More)
	tick(*pos.NextPollAt)
	failed := position()
	require.Equal(t, pos.Cursor, failed.Cursor)
	require.True(t, failed.More)
	require.EqualValues(t, 1, failed.Failures)
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	defer st.Close()
	readers, err = Load(ctx, dir, "host-one", st)
	require.NoError(t, err)
	svc = start(readers[0])
	tick(failed.NextPollAt.Add(-time.Second))
	require.Len(t, pages, 3)
	tick(*failed.NextPollAt)
	tick(*position().NextPollAt)
	require.Equal(t, []string{"1", "1", "2", "2", "1", "1"}, pages)
	require.False(t, position().More)
	tick(now.Add(history + time.Hour))
	expired := position()
	require.True(t, expired.ResyncRequired)
	tick(now.Add(time.Minute))
	require.Equal(t, expired, position())
	catalog, err := svc.EventCatalog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, catalog[0].Health.Gaps)
	require.Equal(t, "history_expired", catalog[0].Health.Failure)
	require.Nil(t, catalog[0].Health.NextPollAt)
	_, err = svc.ResyncSource(ctx, spec.ID, spec.Scope, 2)
	require.Error(t, err)
	_, err = svc.ResyncSource(ctx, spec.ID, spec.Scope, 1)
	require.NoError(t, err)
	require.Empty(t, position().Cursor)
	tick(now)
	require.Len(t, pages, 7)
	for _, id := range []domain.AutomationID{a, b} {
		checks, _, err := svc.Checks(ctx, id, 0, 10)
		require.NoError(t, err)
		require.Len(t, checks, 4)
		require.Equal(t, "baseline", checks[0].Reason)
		require.Equal(t, "baseline", checks[3].Reason)
		runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: id})
		require.NoError(t, err)
		require.Len(t, runs.Items, 2)
		require.Equal(t, base.Add(-2*time.Minute), runs.Items[0].Event.OccurredAt)
		for _, run := range runs.Items {
			data, err := json.Marshal(run.Event)
			require.NoError(t, err)
			for _, private := range []string{secret, "permissions", "private-ref", "untrusted", "agent-login", "title"} {
				require.NotContains(t, string(data), private)
			}
		}
	}
}

func subscribe(t *testing.T, svc *automation.Service, r *Reader, key string) domain.AutomationID {
	t.Helper()
	a, err := svc.Create(t.Context(), automation.CreateInput{Target: domain.AutomationStandalone, RequestID: key, Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DisplayName: key, Prompt: "triage", AccountID: "agent-login",
		Trigger: &domain.AutomationTrigger{Kind: "event", Source: r.spec.ID, Scope: r.spec.Scope, Match: "all"}})
	require.NoError(t, err)
	return a.ID
}

func TestSubscriberJoiningDuringRetryGetsOwnBaseline(t *testing.T) {
	ctx := t.Context()
	_, readers := fixture(t, config)
	r := readers[0]
	st := sqlitetest.MustOpen(t)
	base := time.Unix(1700000000, 0).UTC()
	now := base
	r.clock = func() time.Time { return now }
	retried := false
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/user" {
			return response(200, `{"id":42}`), nil
		}
		if req.URL.Query().Get("page") == "2" {
			if !retried {
				retried = true
				return response(500, secret), nil
			}
			return response(200, "[]"), nil
		}
		if now.Before(base.Add(time.Minute)) {
			return response(200, "[]"), nil
		}
		if now.Before(base.Add(4 * time.Minute)) {
			return response(200, "["+strings.Repeat(`{"pull_request":{}},`, 49)+`{"id":1,"number":1,"state":"open","updated_at":"2023-11-14T22:14:00Z"}]`), nil
		}
		if now.After(base.Add(6 * time.Minute)) {
			return response(200, `[{"id":3,"number":3,"state":"open","updated_at":"2023-11-14T22:19:20Z"}]`), nil
		}
		return response(200, `[{"id":2,"number":2,"state":"open","updated_at":"2023-11-14T22:15:30Z"}]`), nil
	})
	svc := automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: r.clock, Readers: []automation.EventReader{r}})
	tick := func(d time.Duration) { now = base.Add(d); require.NoError(t, svc.Tick(ctx, now)) }
	a := subscribe(t, svc, r, "first")
	tick(0)
	tick(2 * time.Minute)
	tick(150 * time.Second)
	require.True(t, retried)
	now = base.Add(3 * time.Minute)
	b := subscribe(t, svc, r, "second")
	tick(3 * time.Minute)
	tick(5 * time.Minute)
	for id, want := range map[domain.AutomationID]string{a: "matched", b: "baseline"} {
		checks, _, err := svc.Checks(ctx, id, 0, 5)
		require.NoError(t, err)
		require.NotEmpty(t, checks)
		require.Equal(t, "2/2023-11-14T22:15:30Z", checks[0].EventID)
		require.Equal(t, want, checks[0].Reason)
		require.Equal(t, id == a, checks[0].RunID != "")
	}
	tick(7 * time.Minute)
	for _, id := range []domain.AutomationID{a, b} {
		checks, _, err := svc.Checks(ctx, id, 0, 1)
		require.NoError(t, err)
		require.Len(t, checks, 1)
		require.Equal(t, "3/2023-11-14T22:19:20Z", checks[0].EventID)
		require.NotEmpty(t, checks[0].RunID)
	}
}

func TestFractionalGitLabBaseline(t *testing.T) {
	ctx := t.Context()
	_, readers := fixture(t, strings.Replace(config, "github", "gitlab", 1))
	r := readers[0]
	now := time.Unix(1700000000, 800000000).UTC()
	r.clock = func() time.Time { return now }
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/api/v4/user" {
			return response(200, `{"id":42}`), nil
		}
		return response(200, `[{"id":1,"iid":2,"state":"opened","updated_at":"2023-11-14T22:13:20.300Z"}]`), nil
	})
	st := sqlitetest.MustOpen(t)
	svc := automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: r.clock, Readers: []automation.EventReader{r}})
	id := subscribe(t, svc, r, "fractional")
	require.NoError(t, svc.Tick(ctx, now))
	now = now.Add(2 * time.Minute)
	require.NoError(t, svc.Tick(ctx, now))
	checks, _, err := svc.Checks(ctx, id, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "baseline", checks[0].Reason)
	require.Empty(t, checks[0].RunID)
}

func TestProbeCooldownSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	dir, _ := fixture(t, config, strings.Replace(config, "Repo", "other", 1))
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	now := time.Unix(1700000000, 0).UTC()
	load := func() (*automation.Service, []*Reader) {
		rs, err := Load(ctx, dir, "host-one", st)
		require.NoError(t, err)
		var sources []automation.EventReader
		for _, r := range rs {
			r.clock = func() time.Time { return now }
			health, err := st.AutomationSourceHealth(ctx, r.spec.Stream())
			require.NoError(t, err)
			require.Equal(t, domain.SourceHealth{}, health)
			sources = append(sources, r)
		}
		return automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Clock: rs[0].clock, Readers: sources}), rs
	}
	svc, rs := load()
	subscribe(t, svc, rs[1], "scheduled")
	rs[0].transport = transport(func(*http.Request) (*http.Response, error) {
		resp := response(429, secret)
		resp.Header.Set("Retry-After", "120")
		return resp, nil
	})
	result, err := svc.TestSource(ctx, rs[0].spec.ID, rs[0].spec.Scope)
	require.NoError(t, err)
	require.Equal(t, "rate_limited", result.Failure)
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	defer st.Close()
	svc, rs = load()
	calls := 0
	rs[1].transport = transport(func(*http.Request) (*http.Response, error) { calls++; return response(401, secret), nil })
	now = now.Add(time.Minute)
	require.NoError(t, svc.Tick(ctx, now))
	require.Zero(t, calls)
	now = now.Add(2 * time.Minute)
	require.NoError(t, svc.Tick(ctx, now))
	require.Equal(t, 1, calls)
}

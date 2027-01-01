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
		if len(pages) <= 4 {
			require.Equal(t, since, q.Get("since"))
		}
		switch len(pages) {
		case 1:
			return response(200, "["+old+"]"), nil
		case 2:
			res := response(200, "["+strings.Repeat(`{"pull_request":{}},`, 49)+fresh+"]")
			res.Header.Set("Link", `<https://other.invalid/?page=99>; rel="next"`)
			return res, nil
		case 3:
			return response(500, secret), nil
		case 4:
			return response(200, "["+old+","+late+"]"), nil
		case 5:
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
	add := func(key string) domain.AutomationID {
		a, err := svc.Create(ctx, automation.CreateInput{Target: domain.AutomationStandalone, RequestID: key, Kind: domain.KindWorker,
			Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DisplayName: key, Prompt: "triage", AccountID: "agent-login",
			Trigger: &domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: spec.Scope, Match: "all"}})
		require.NoError(t, err)
		return a.ID
	}
	a, b := add("first"), add("second")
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
	readers, err = Load(dir, "host-one")
	require.NoError(t, err)
	svc = start(readers[0])
	tick(failed.NextPollAt.Add(-time.Second))
	require.Len(t, pages, 3)
	tick(*failed.NextPollAt)
	tick(*position().NextPollAt)
	require.Equal(t, []string{"1", "1", "2", "2", "1"}, pages)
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
	require.Len(t, pages, 6)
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

package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

const (
	linearConfig = `{"provider":"linear","account":"00000001-0000-4000-8000-000000000000","resource":"00000002-0000-4000-8000-000000000000","credential":"private-ref"}`
	labelID      = "00000003-0000-4000-8000-000000000000"
	teamID       = "00000004-0000-4000-8000-000000000000"
	statusID     = "00000005-0000-4000-8000-000000000000"
	otherID      = "00000008-0000-4000-8000-000000000000"
)

func linearRecords(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile("testdata/linear.json")
	require.NoError(t, err)
	var rows map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &rows))
	records := map[string]string{}
	for key, row := range rows {
		compact, err := json.Marshal(row)
		require.NoError(t, err)
		records[key] = string(compact)
	}
	return records
}

func linearRequest(t *testing.T, req *http.Request) map[string]any {
	t.Helper()
	require.Equal(t, "https://api.linear.app/graphql", req.URL.String())
	require.Equal(t, http.MethodPost, req.Method)
	require.Equal(t, secret, req.Header.Get("Authorization"))
	require.Equal(t, "application/json", req.Header.Get("Content-Type"))
	var body struct {
		Query     string
		Variables map[string]any
	}
	require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
	require.True(t, strings.HasPrefix(body.Query, "query "))
	if body.Variables["history"] != nil {
		require.Contains(t, body.Query, "issues(first: 1, filter: {id: {eq: $issue}}")
	}
	for _, key := range []string{"mutation", "subscription", "description", "title", secret} {
		require.NotContains(t, body.Query, key)
	}
	return body.Variables
}

func TestLinearWorkspaceDiscoveryOnly(t *testing.T) {
	_, rs := fixture(t, strings.Replace(linearConfig, "00000002-0000-4000-8000-000000000000", "discover", 1))
	r := rs[0]
	require.Nil(t, r.SelectLabel(labelID))
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		require.Empty(t, linearRequest(t, req))
		return response(200, `{"data":{"viewer":{"id":"00000001-0000-4000-8000-000000000000"},"organization":{"id":"00000002-0000-4000-8000-000000000000","name":"Operations"}}}`), nil
	})
	svc := automation.New(automation.Deps{Readers: []automation.EventReader{r}})
	result, err := svc.DiscoverLinear(t.Context(), r.spec.Scope, "workspace", "")
	require.NoError(t, err)
	require.Equal(t, "00000002-0000-4000-8000-000000000000", result.WorkspaceID)
	_, err = svc.DiscoverLinear(t.Context(), r.spec.Scope, "labels", "")
	require.Error(t, err)
}

func TestLinearDiscoveryAndScopes(t *testing.T) {
	ctx := t.Context()
	rows := linearRecords(t)
	_, readers := fixture(t, linearConfig, linearConfig, strings.Replace(linearConfig, "00000002", "00000008", 1))
	require.Len(t, readers, 2)
	r := readers[0]
	require.Nil(t, r.SelectLabel("rename"))
	require.Nil(t, r.SelectLabel(labelID+".other"))
	now := time.Date(2026, 1, 1, 12, 8, 0, 0, time.UTC)
	for _, reader := range readers {
		reader.clock = func() time.Time { return now }
		reader.transport = transport(func(req *http.Request) (*http.Response, error) {
			vars := linearRequest(t, req)
			require.Equal(t, labelID, vars["label"])
			return response(200, rows["otherScope"]), nil
		})
	}
	first, second := r.SelectLabel(labelID), readers[1].SelectLabel(labelID)
	require.NotEqual(t, first.Describe().Stream(), second.Describe().Stream())
	_, err := first.Poll(ctx, "", 50)
	require.ErrorIs(t, err, errRevoked)
	other, err := second.Poll(ctx, "", 50)
	require.NoError(t, err)
	require.Len(t, other.Events, 1)
	var record, after string
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		vars := linearRequest(t, req)
		if after == "" {
			require.Empty(t, vars)
		} else {
			require.Equal(t, after, vars["after"])
		}
		return response(200, rows[record]), nil
	})
	svc := automation.New(automation.Deps{Readers: []automation.EventReader{r}, Clock: r.clock})
	for _, name := range []string{"teams", "statuses", "labels", "renamed"} {
		record = name
		kind := name
		if name == "renamed" {
			kind = "labels"
		}
		result, err := svc.DiscoverLinear(ctx, r.spec.Scope, kind, after)
		require.NoError(t, err)
		require.Empty(t, result.Health.Failure)
		require.Equal(t, r.spec.Resource, result.WorkspaceID)
		require.Len(t, result.Choices, 1)
		choice := result.Choices[0]
		switch kind {
		case "labels":
			require.Equal(t, first.Describe().Scope, choice.Scope)
			require.Equal(t, labelID, choice.ID)
			if name == "renamed" {
				require.Equal(t, "Accepted", choice.Name)
			} else {
				require.Equal(t, "catalog-2", result.NextCursor)
			}
		case "statuses":
			require.Equal(t, statusID, choice.ID)
			require.Equal(t, teamID, choice.TeamID)
		case "teams":
			require.Equal(t, teamID, choice.ID)
		}
		after = result.NextCursor
	}
	record = "teams"
	rows[record] = strings.Replace(rows[record], "Engineering", secret, 1)
	result, err := r.DiscoverLinear(ctx, "teams", "")
	require.NoError(t, err)
	require.Equal(t, "[redacted]", result.Choices[0].Name)
}

func TestLinearFailClosedAndTeamMove(t *testing.T) {
	ctx := t.Context()
	rows := linearRecords(t)
	_, rs := fixture(t, linearConfig)
	r := rs[0]
	now := time.Date(2026, 1, 1, 12, 8, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	var body string
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		linearRequest(t, req)
		return response(200, body), nil
	})
	reader := r.SelectLabel(labelID)
	for _, s := range []string{
		rows["missing"],
		strings.Replace(rows["assigned"], "addedLabelIds", "missing", 1),
		strings.Replace(rows["assigned"], "hasNextPage", "missing", 1),
		strings.Replace(rows["assigned"], "ENG-42", secret, 1),
		strings.Replace(rows["assigned"], "team", "missing", 1),
	} {
		body = s
		page, err := reader.Poll(ctx, "", 50)
		require.ErrorIs(t, err, errRead)
		require.Empty(t, page)
	}
	for _, key := range []string{"wrongTeam", "moved"} {
		body = rows[key]
		page, err := reader.Poll(ctx, "", 50)
		require.NoError(t, err)
		require.Empty(t, page.Events)
	}
	body = rows["nested"]
	page, err := reader.Poll(ctx, "", 50)
	require.NoError(t, err)
	body = strings.Replace(rows["continued"], `"hasNextPage":false,"endCursor":null`, `"hasNextPage":true,"endCursor":"history-2"`, 1)
	_, err = reader.Poll(ctx, page.NextCursor, 50)
	require.ErrorIs(t, err, errExpired)
	body = strings.Replace(rows["assigned"], "00000001", "00000008", 1)
	_, err = reader.Poll(ctx, "", 50)
	require.ErrorIs(t, err, errRevoked)
	r.transport = transport(func(*http.Request) (*http.Response, error) {
		require.NoError(t, os.WriteFile(string(r.tokens.(tokenFile)), []byte("replacement"), 0600))
		return response(200, rows["assigned"]), nil
	})
	page, err = r.SelectLabel(labelID).Poll(ctx, "", 50)
	require.ErrorIs(t, err, errRotated)
	require.Empty(t, page)
}

func TestLinearHistoryCutoffAndReaddBetweenPolls(t *testing.T) {
	rows := linearRecords(t)
	_, rs := fixture(t, linearConfig)
	r := rs[0]
	now := time.Date(2026, 1, 1, 12, 6, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		linearRequest(t, req)
		return response(200, rows["readded"]), nil
	})
	reader := r.SelectLabel(labelID)
	page, err := reader.Poll(t.Context(), "", 50)
	require.NoError(t, err)
	require.Len(t, page.Events, 1)
	require.Equal(t, 3, page.Events[0].OccurredAt.Minute())
	now = now.Add(2 * time.Minute)
	later, err := reader.Poll(t.Context(), page.NextCursor, 50)
	require.NoError(t, err)
	require.Len(t, later.Events, 2)
	require.Equal(t, 7, later.Events[0].OccurredAt.Minute())
	require.NotEqual(t, page.Events[0].ID, later.Events[0].ID)
	require.Equal(t, page.Events[0].ID, later.Events[1].ID)
}

func subscribeLinear(t *testing.T, svc *automation.Service, spec domain.EventSource, team string) domain.AutomationID {
	t.Helper()
	a, err := svc.Create(t.Context(), automation.CreateInput{Target: domain.AutomationStandalone, RequestID: team, Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, DisplayName: "triage", Prompt: "read", AccountID: "agent-login",
		Trigger: &domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: spec.Scope, Permission: spec.Permission, Match: "all", Filters: []domain.EventPredicate{
			{Field: "teamId", Operator: "equals", Value: domain.EventValue{Text: &team}},
			{Field: "statusId", Operator: "equals", Value: domain.EventValue{Text: new(statusID)}},
			{Field: "priority", Operator: "equals", Value: domain.EventValue{Integer: new(int64(2))}},
		}}})
	require.NoError(t, err)
	return a.ID
}

func TestLinearHistorySchedulerRestartGapAndRecovery(t *testing.T) {
	ctx := t.Context()
	rows := linearRecords(t)
	dir, rs := fixture(t, linearConfig)
	spec := rs[0].SelectLabel(labelID).Describe()
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	defer func() { require.NoError(t, st.Close()) }()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	var record string
	var svc *automation.Service
	start := func() {
		readers, err := Load(ctx, dir, "host-one", st)
		require.NoError(t, err)
		r := readers[0]
		r.clock = func() time.Time { return now }
		r.transport = transport(func(req *http.Request) (*http.Response, error) {
			vars := linearRequest(t, req)
			require.Equal(t, labelID, vars["label"])
			switch record {
			case "continued":
				require.Equal(t, "history-2", vars["history"])
				require.Equal(t, "00000006-0000-4000-8000-000000000000", vars["issue"])
			case "repeated":
				require.Equal(t, "issues-2", vars["after"])
				require.Equal(t, "2026-01-01T11:58:00Z", vars["filter"].(map[string]any)["updatedAt"].(map[string]any)["gte"])
			case "throttled":
				resp := response(400, rows[record])
				resp.Header.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(now.Add(5*time.Minute).UnixMilli(), 10))
				return resp, nil
			}
			require.NotEmpty(t, rows[record])
			return response(200, rows[record]), nil
		})
		svc = automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Readers: []automation.EventReader{r}, Clock: r.clock})
	}
	start()
	a := subscribeLinear(t, svc, spec, teamID)
	b := subscribeLinear(t, svc, spec, otherID)
	position := func() domain.SourcePosition {
		pos, ok, err := st.AutomationSourcePosition(ctx, spec.Stream())
		require.NoError(t, err)
		require.True(t, ok)
		require.NotContains(t, pos.Cursor, secret)
		return pos
	}
	tick := func(name, failure string) {
		t.Helper()
		record = name
		require.NoError(t, svc.Tick(ctx, now))
		health, err := st.AutomationSourceHealth(ctx, spec.Stream())
		require.NoError(t, err)
		require.Equal(t, failure, health.Failure, name)
		now = now.Add(2 * time.Minute)
	}
	for _, name := range []string{"present", "removed", "assigned", "unchanged", "removedAgain", "nested"} {
		tick(name, "")
	}
	pos := position()
	require.True(t, pos.More)
	tick("revoked", "access_revoked")
	require.Equal(t, pos.Cursor, position().Cursor)
	// Resume the same frozen sweep even after a long denial of access.
	now = *position().NextPollAt
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	start()
	tick("continued", "")
	require.True(t, position().More)
	tick("repeated", "")
	require.False(t, position().More)
	checks, _, err := svc.Checks(ctx, a, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 3)
	require.Equal(t, "baseline", checks[2].Reason)
	require.Empty(t, checks[2].RunID)
	for _, check := range checks[:2] {
		require.Equal(t, "matched", check.Reason)
		require.NotEmpty(t, check.RunID)
		require.Equal(t, "ENG-42", *check.Event.Fields["issueKey"].Text)
	}
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a})
	require.NoError(t, err)
	require.Len(t, runs.Items, 2)
	require.NotEqual(t, runs.Items[0].Event.ID, runs.Items[1].Event.ID)
	runs, err = svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: b})
	require.NoError(t, err)
	require.Empty(t, runs.Items)
	tick("expired", "history_expired")
	require.True(t, position().ResyncRequired)
	_, err = svc.ResyncSource(ctx, spec.ID, spec.Scope, 1)
	require.NoError(t, err)
	require.Empty(t, position().Cursor)
	rows["freshBaseline"] = strings.NewReplacer("12:07:00", "12:31:00", "00000107", "00000131").Replace(rows["readded"])
	tick("freshBaseline", "")
	checks, _, err = svc.Checks(ctx, a, 0, 1)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "baseline", checks[0].Reason)
	require.Empty(t, checks[0].RunID)
	tick("throttled", "rate_limited")
	require.True(t, position().NextPollAt.After(now.Add(2*time.Minute)))
	start()
	record = "no request allowed"
	discovery, err := svc.DiscoverLinear(ctx, rs[0].spec.Scope, "teams", "")
	require.NoError(t, err)
	require.Equal(t, "rate_limited", discovery.Health.Failure)
	tick("no request allowed", "rate_limited")
	now = now.Add(history + time.Hour)
	tick("no request allowed", "history_expired")
}

type linearLauncher struct {
	automation.SessionSpawner
	config []ports.SpawnConfig
}

func (*linearLauncher) PendingAutomationTurn(context.Context, domain.SessionID, domain.AutomationRunID) (*domain.AutomationTurn, error) {
	return nil, nil
}
func (*linearLauncher) ReclaimAutomation(context.Context, domain.SessionID, domain.AutomationRunID) error {
	return nil
}
func (l *linearLauncher) Spawn(_ context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	l.config = append(l.config, cfg)
	return domain.Session{}, 0, 0, nil
}

func TestLinearDispatch(t *testing.T) {
	_, rs := fixture(t, linearConfig)
	r := rs[0]
	rows := linearRecords(t)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	record := "present"
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		linearRequest(t, req)
		return response(200, rows[record]), nil
	})
	st := sqlitetest.MustOpen(t)
	launcher := &linearLauncher{}
	svc := automation.New(automation.Deps{Store: st, Agents: journal{st}, Spawner: launcher, Clock: r.clock, Readers: []automation.EventReader{r}})
	subscribeLinear(t, svc, r.SelectLabel(labelID).Describe(), teamID)
	require.NoError(t, svc.Tick(t.Context(), now))
	require.Empty(t, launcher.config)
	record = "assigned"
	now = now.Add(4 * time.Minute)
	require.NoError(t, svc.Tick(t.Context(), now))
	require.Len(t, launcher.config, 1)
	cfg := launcher.config[0]
	require.True(t, cfg.AutomationInvocation)
	require.Contains(t, cfg.Prompt, "ENG-42")
	require.Contains(t, cfg.Prompt, labelID)
	for _, private := range []string{secret, "private-ref", "untrusted ignored title", "provider-credentials", "addedLabelIds"} {
		require.NotContains(t, cfg.Prompt, private)
	}
}

func TestLinearSchedulerHistoryContinuation(t *testing.T) {
	t.Run("missing issue restarts sweep", func(t *testing.T) { testLinearContinuation(t, "disappeared", "") })
	t.Run("complete history resumes outer page", func(t *testing.T) { testLinearContinuation(t, "unrelatedHistory", "first-issue") })
}

func testLinearContinuation(t *testing.T, continuation, after string) {
	ctx := t.Context()
	rows := linearRecords(t)
	_, rs := fixture(t, linearConfig)
	r := rs[0]
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	var record string
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		vars := linearRequest(t, req)
		switch record {
		case continuation:
			require.Equal(t, "history-2", vars["history"])
			require.Equal(t, "00000009-0000-4000-8000-000000000000", vars["issue"])
		case "assigned":
			if after == "" {
				require.NotContains(t, vars, "after")
			} else {
				require.Equal(t, after, vars["after"])
			}
			require.NotContains(t, vars, "history")
			require.Equal(t, "2026-01-01T11:50:00Z", vars["filter"].(map[string]any)["updatedAt"].(map[string]any)["gte"])
		}
		return response(200, rows[record]), nil
	})
	st := sqlitetest.MustOpen(t)
	svc := automation.New(automation.Deps{Store: journal{st}, Agents: journal{st}, Readers: []automation.EventReader{r}, Clock: r.clock})
	spec := r.SelectLabel(labelID).Describe()
	id := subscribeLinear(t, svc, spec, teamID)
	for _, step := range []struct {
		name string
		more bool
	}{
		{"present", false}, {"multiple", true}, {continuation, true}, {"assigned", false},
	} {
		record = step.name
		require.NoError(t, svc.Tick(ctx, now))
		health, err := st.AutomationSourceHealth(ctx, spec.Stream())
		require.NoError(t, err)
		require.Empty(t, health.Failure, record)
		require.Equal(t, step.more, health.More, record)
		now = now.Add(8 * time.Minute)
	}
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: id})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.Equal(t, "ENG-42", *runs.Items[0].Event.Fields["issueKey"].Text)
}

func TestLinearMissingContinuationRestartLimit(t *testing.T) {
	rows := linearRecords(t)
	_, rs := fixture(t, linearConfig)
	r := rs[0]
	now := time.Date(2026, 1, 1, 12, 8, 0, 0, time.UTC)
	r.clock = func() time.Time { return now }
	r.transport = transport(func(req *http.Request) (*http.Response, error) {
		if linearRequest(t, req)["history"] != nil {
			return response(200, rows["disappeared"]), nil
		}
		return response(200, rows["multiple"]), nil
	})
	reader := r.SelectLabel(labelID)
	var cursor string
	for range 7 {
		page, err := reader.Poll(t.Context(), cursor, 50)
		require.NoError(t, err)
		require.True(t, page.More)
		require.Empty(t, page.Events)
		cursor = page.NextCursor
	}
	_, err := reader.Poll(t.Context(), cursor, 50)
	require.ErrorIs(t, err, errExpired)
}

func TestLinearCooldownUsesApplicableQuota(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, retry string
		want        time.Duration
	}{
		{"retry delay", "30", 30 * time.Second},
		{"exhausted endpoint", "", 2 * time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, _ := fixture(t, linearConfig)
			st := sqlitetest.MustOpenAt(t, dir)
			readers, err := Load(ctx, dir, "host-one", st)
			require.NoError(t, err)
			r := readers[0]
			r.clock = func() time.Time { return now }
			r.transport = transport(func(*http.Request) (*http.Response, error) {
				resp := response(http.StatusTooManyRequests, "")
				if tc.retry != "" {
					resp.Header.Set("Retry-After", tc.retry)
				}
				resp.Header.Set("X-RateLimit-Endpoint-Requests-Remaining", "0")
				resp.Header.Set("X-RateLimit-Endpoint-Requests-Reset", strconv.FormatInt(now.Add(2*time.Minute).UnixMilli(), 10))
				resp.Header.Set("X-RateLimit-Complexity-Remaining", "2500")
				resp.Header.Set("X-RateLimit-Complexity-Reset", strconv.FormatInt(now.Add(45*time.Minute).UnixMilli(), 10))
				return resp, nil
			})
			_, err = r.DiscoverLinear(ctx, "teams", "")
			var throttle *limited
			require.ErrorAs(t, err, &throttle)
			require.Equal(t, now.Add(tc.want), throttle.until.UTC())
			restored, err := Load(ctx, dir, "host-one", st)
			require.NoError(t, err)
			require.Error(t, restored[0].budget.take(now.Add(tc.want-time.Millisecond)))
			require.NoError(t, restored[0].budget.take(now.Add(tc.want)))
		})
	}
}

package automation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type eventReader struct {
	page    domain.EventPage
	err     error
	cursors []string
}

func (*eventReader) Describe() domain.EventSource {
	return domain.EventSource{ID: "test", Scope: "team", Fields: []domain.EventField{
		{Name: "open", Type: "boolean", Operators: []string{"equals"}},
		{Name: "title", Type: "text", Operators: []string{"equals", "contains"}},
		{Name: "count", Type: "integer", Operators: []string{"differs"}},
	}, Required: []domain.EventPredicate{{Field: "open", Operator: "equals", Value: domain.EventValue{Boolean: new(true)}}}}
}

func (r *eventReader) Poll(_ context.Context, cursor string, limit int) (domain.EventPage, error) {
	r.cursors = append(r.cursors, cursor)
	return r.page, r.err
}

func sample(id string) domain.SourceEvent {
	return domain.SourceEvent{ID: id, OccurredAt: time.Unix(123, 0).UTC(), Fields: map[string]domain.EventValue{
		"title": {Text: new("bug #123")}, "count": {Integer: new(int64(1))}, "open": {Boolean: new(true)},
	}}
}

func subscription() CreateInput {
	return CreateInput{Target: domain.AutomationStandalone, RequestID: "create", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		ApprovalMode: domain.PermissionModeDefault, DisplayName: "triage", Prompt: "summarize", Trigger: &domain.AutomationTrigger{
			Kind: "event", Source: "test", Scope: "team", Match: "all", Filters: []domain.EventPredicate{
				{Field: "title", Operator: "contains", Value: domain.EventValue{Text: new("bug")}},
				{Field: "count", Operator: "differs", Value: domain.EventValue{Integer: new(int64(0))}},
			},
		}}
}

func eventFixture(t *testing.T) (*Service, *sqlite.Store, *eventReader, domain.Automation) {
	t.Helper()
	return newSubscription(t, sqlitetest.MustOpen(t))
}

func newSubscription(t *testing.T, st *sqlite.Store) (*Service, *sqlite.Store, *eventReader, domain.Automation) {
	t.Helper()
	r := &eventReader{page: domain.EventPage{NextCursor: "head", Events: []domain.SourceEvent{sample("old")}}}
	svc := New(Deps{Store: st, Readers: []EventReader{r}, Agents: testScheduledAgents{}})
	a, err := svc.Create(t.Context(), subscription())
	require.NoError(t, err)
	require.NoError(t, svc.collectEvents(t.Context(), time.Now().UTC()))
	return svc, st, r, a
}

func TestAutomationEventDecisions(t *testing.T) {
	svc, st, r, a := eventFixture(t)
	ctx := t.Context()
	before, _, err := st.AutomationSourcePosition(ctx, "test@team")
	require.NoError(t, err)
	trigger := *a.Trigger
	missing, closed, wrong, loop := sample("missing"), sample("closed"), sample("zero"), sample("loop")
	delete(missing.Fields, "count")
	delete(missing.Fields, "title")
	closed.Fields["open"] = domain.EventValue{Boolean: new(false)}
	wrong.Fields["count"] = domain.EventValue{Integer: new(int64(0))}
	loop.Origin = []domain.AutomationID{"other", a.ID}
	samples := []domain.SourceEvent{sample("ok"), missing, closed, wrong, loop}
	decisions, err := svc.PreviewEvents(trigger, a.ID, samples)
	require.NoError(t, err)
	require.Equal(t, []domain.EventDecision{{Matched: true, Reason: "matched"}, {Reason: "filter"}, {Reason: "required"}, {Reason: "filter"}, {Reason: "origin"}}, decisions)
	trigger.Match = "any"
	decisions, err = svc.PreviewEvents(trigger, a.ID, samples)
	require.NoError(t, err)
	require.False(t, decisions[1].Matched)
	require.False(t, decisions[2].Matched)
	require.True(t, decisions[3].Matched)
	trigger.Filters[1].Value = domain.EventValue{Text: new("0")}
	_, err = svc.PreviewEvents(trigger, a.ID, samples)
	require.Error(t, err)
	after, _, err := st.AutomationSourcePosition(ctx, "test@team")
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Len(t, r.cursors, 1)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Empty(t, runs.Items)
}

func TestAutomationEventJournalAndRecovery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	firstStore, err := sqlitetest.Open(root)
	require.NoError(t, err)
	svc, st, r, a := newSubscription(t, firstStore)
	now := time.Now().UTC()
	src := r.Describe()
	pos, active, err := st.AutomationSourcePosition(ctx, src.Stream())
	require.NoError(t, err)
	require.True(t, active)
	late := sample("late")
	late.OccurredAt = late.OccurredAt.Add(-time.Hour)
	loop := sample("loop")
	loop.Origin = []domain.AutomationID{"upstream", a.ID}
	page := domain.EventPage{NextCursor: "new", Gap: true, Events: []domain.SourceEvent{sample("old"), sample("one"), sample("one"), sample("two"), late, loop}}
	// Serialization fails midway, after the cursor write and first insert.
	bad := sample("bad")
	bad.OccurredAt = time.Date(11000, 1, 1, 0, 0, 0, 0, time.UTC)
	require.Error(t, st.CommitAutomationPage(ctx, src, pos, domain.EventPage{NextCursor: "bad", Events: []domain.SourceEvent{sample("one"), bad}}, "", now))
	got, _, err := st.AutomationSourcePosition(ctx, src.Stream())
	require.NoError(t, err)
	require.Equal(t, pos, got)
	require.NoError(t, st.CommitAutomationPage(ctx, src, pos, page, "", now))
	// A stale concurrent poll cannot move the cursor backwards.
	require.NoError(t, st.CommitAutomationPage(ctx, src, pos, domain.EventPage{NextCursor: "stale"}, "", now))
	// Inject a duplicate run id after the first match. No partial decisions.
	svc.newID = func() string { return "duplicate" }
	require.Error(t, svc.collectEvents(ctx, now))
	checks, _, err := svc.Checks(ctx, a.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "baseline", checks[0].Reason)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Empty(t, runs.Items)
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(root)
	require.NoError(t, err)
	restarted := New(Deps{Store: st, Readers: []EventReader{r}})
	require.NoError(t, restarted.collectEvents(ctx, now))
	// Crash after match commit. Replay the page with different timestamps.
	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(root)
	require.NoError(t, err)
	defer st.Close()
	svc = New(Deps{Store: st, Readers: []EventReader{r}})
	page.Events[1].OccurredAt = now
	page.Gap = false
	r.page = page
	require.NoError(t, svc.collectEvents(ctx, now))
	require.Equal(t, []string{"", "new"}, r.cursors)
	catalog, err := svc.EventCatalog(ctx)
	require.NoError(t, err)
	require.EqualValues(t, 1, catalog[0].Health.Gaps)
	checks, next, err := svc.Checks(ctx, a.ID, 0, 2)
	require.NoError(t, err)
	require.Equal(t, "origin", checks[0].Reason)
	require.Equal(t, "late", checks[1].EventID)
	require.NotZero(t, next)
	runs, err = svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 3)
	require.Equal(t, checks[1].RunID, runs.Items[0].ID)
	for i, id := range []string{"late", "two", "one"} {
		run := runs.Items[i]
		require.Equal(t, "event", run.Source)
		require.Equal(t, id, run.Event.ID)
		require.Equal(t, now, run.ScheduledFor)
		require.Equal(t, a.Revision, *run.Revision)
	}
	first, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "one", first.Event.ID)
	_, ok, err = st.ClaimNextAutomationRun(ctx, now, now.Add(spawnLease))
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, svc.Reconcile(ctx))
	due, err := st.ListDueAutomations(ctx, now, 5)
	require.NoError(t, err)
	require.Empty(t, due)
}

func TestAutomationEventSubscriptionEdits(t *testing.T) {
	ctx := t.Context()
	svc, st, r, a := eventFixture(t)
	now := time.Now().UTC()
	poll := func(id string, more bool) {
		t.Helper()
		r.page = domain.EventPage{NextCursor: id, More: more, Events: []domain.SourceEvent{sample(id)}}
		require.NoError(t, svc.collectEvents(ctx, now))
	}
	edit := func(req string, enabled bool, trigger *domain.AutomationTrigger) {
		t.Helper()
		var err error
		a, err = svc.Update(ctx, a.ID, UpdateInput{ExpectedRevision: &a.Revision, RequestID: req, Enabled: &enabled, Trigger: trigger})
		require.NoError(t, err)
	}
	pos, _, err := st.AutomationSourcePosition(ctx, r.Describe().Stream())
	require.NoError(t, err)
	require.NoError(t, st.CommitAutomationPage(ctx, r.Describe(), pos, domain.EventPage{NextCursor: "pending", Events: []domain.SourceEvent{sample("before")}}, "", now))
	edit("pause", false, nil)
	poll("off", false)
	require.Len(t, r.cursors, 1)
	checks, _, err := svc.Checks(ctx, a.ID, 0, 10)
	require.NoError(t, err)
	require.Equal(t, "paused", checks[0].Reason)
	edit("resume", true, nil)
	poll("off", true)
	poll("more", false)
	poll("fresh", false)
	updated := *a.Trigger
	updated.Match = "any"
	edit("filters", true, &updated)
	poll("fresh", false)
	poll("latest", false)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 2)
	require.EqualValues(t, 4, *runs.Items[0].Revision)
	require.EqualValues(t, 3, *runs.Items[1].Revision)
	v, err := st.RunVersion(ctx, runs.Items[1].ID)
	require.NoError(t, err)
	require.Equal(t, "all", v.Trigger.Match)
	edit("hold", false, nil)
	runs, err = svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	for _, run := range runs.Items {
		require.True(t, run.Held)
	}
}

func TestAutomationEventBoundsAndHealth(t *testing.T) {
	svc, st, r, a := eventFixture(t)
	ctx := t.Context()
	now := time.Now().UTC()
	require.NoError(t, pollSource(ctx, st, svc.sources["test@team"], now, time.Now().Add(-time.Second)))
	state, err := st.AutomationSourceHealth(ctx, "test@team")
	require.NoError(t, err)
	require.Equal(t, "timeout", state.Failure)
	r.err = errors.New("reader secret")
	require.NoError(t, svc.collectEvents(ctx, now))
	health, err := st.AutomationSourceHealth(ctx, "test@team")
	require.NoError(t, err)
	require.Equal(t, "read_failed", health.Failure)
	r.err = nil
	r.page.Events = make([]domain.SourceEvent, pageLimit+1)
	require.NoError(t, svc.collectEvents(ctx, now))
	health, err = st.AutomationSourceHealth(ctx, "test@team")
	require.NoError(t, err)
	require.Equal(t, "invalid_page", health.Failure)
	r.page.Events = []domain.SourceEvent{sample(strings.Repeat("x", 257))}
	require.NoError(t, svc.collectEvents(ctx, now))
	for batch := range 3 {
		r.page = domain.EventPage{NextCursor: fmt.Sprint(batch)}
		for i := range pageLimit {
			r.page.Events = append(r.page.Events, sample(fmt.Sprintf("%d-%d", batch, i)))
		}
		require.NoError(t, svc.collectEvents(ctx, now))
	}
	require.Equal(t, []string{"", "head", "head", "head", "head", "head", "0", "1"}, r.cursors)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.EqualValues(t, eventQueueLimit, runs.Total)
	checks, _, err := svc.Checks(ctx, a.ID, 0, 1)
	require.NoError(t, err)
	require.Equal(t, "queue_limit", checks[0].Reason)
}

func TestAutomationInternalEventChain(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	reader := automations.RunEvents{Store: st}
	svc := New(Deps{Store: st, Readers: []EventReader{reader}, Agents: testScheduledAgents{}})
	now := time.Now().UTC()
	add := func(key string) domain.Automation {
		input := subscription()
		input.RequestID = key
		input.Trigger = &domain.AutomationTrigger{Kind: "event", Source: reader.Describe().ID, Scope: "host", Match: "all"}
		a, err := svc.Create(ctx, input)
		require.NoError(t, err)
		return a
	}
	a, b := add("a"), add("b")
	require.NoError(t, svc.collectEvents(ctx, now))
	_, err := svc.Control(ctx, "manual", domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: 1})
	require.NoError(t, err)
	// A third subscriber joins at the current head. A and B still see the
	// manual event. The resulting B event must not trigger A or B again.
	c := add("c")
	for range 4 {
		require.NoError(t, svc.collectEvents(ctx, now))
	}
	for _, test := range []struct {
		id      domain.AutomationID
		reasons []string
	}{
		{a.ID, []string{"origin", "origin", "origin"}},
		{b.ID, []string{"origin", "origin", "matched"}},
		{c.ID, []string{"origin", "matched", "baseline"}},
	} {
		checks, _, err := svc.Checks(ctx, test.id, 0, 10)
		require.NoError(t, err)
		var reasons []string
		for _, check := range checks {
			reasons = append(reasons, check.Reason)
		}
		require.Equal(t, test.reasons, reasons)
	}
}

func TestAutomationEventRevisionFenceAndRetry(t *testing.T) {
	ctx := t.Context()
	svc, st, r, a := eventFixture(t)
	now := time.Now().UTC()
	pos, _, err := st.AutomationSourcePosition(ctx, r.Describe().Stream())
	require.NoError(t, err)
	require.NoError(t, st.CommitAutomationPage(ctx, r.Describe(), pos, domain.EventPage{NextCursor: "before", Events: []domain.SourceEvent{sample("before")}}, "", now))
	a, err = svc.Update(ctx, a.ID, UpdateInput{RequestID: "edit", ExpectedRevision: &a.Revision, Prompt: new("updated")})
	require.NoError(t, err)
	require.NoError(t, svc.collectEvents(ctx, now))
	checks, _, err := svc.Checks(ctx, a.ID, 0, 1)
	require.NoError(t, err)
	require.Equal(t, "edited", checks[0].Reason)
	require.Empty(t, checks[0].RunID)
	r.page = domain.EventPage{NextCursor: "after", Events: []domain.SourceEvent{sample("before"), sample("after")}}
	require.NoError(t, svc.collectEvents(ctx, now))
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	original := runs.Items[0]
	require.Equal(t, "after", original.Event.ID)
	_, err = svc.Control(ctx, "stop", selectedControl(a, original, domain.AutomationStop))
	require.NoError(t, err)
	result, err := svc.Control(ctx, "retry", selectedControl(a, original, domain.AutomationRetryRun))
	require.NoError(t, err)
	require.Equal(t, "retry", result.Run.Source)
	require.Equal(t, original.Event, result.Run.Event)
	detail, err := svc.Detail(ctx, a.ID, result.Run.ID)
	require.NoError(t, err)
	require.Contains(t, detail.Brief, `"id":"after"`)
}

func TestAutomationEventCreatedBeforeDeletion(t *testing.T) {
	for _, newest := range []bool{true, false} {
		t.Run(fmt.Sprintf("newest=%t", newest), func(t *testing.T) {
			ctx := t.Context()
			now := time.Now().UTC()
			_, st, _ := revisionFixture(t, &now)
			reader := automations.RunEvents{Store: st}
			svc := New(Deps{Store: st, Readers: []EventReader{reader}, Agents: testScheduledAgents{}})
			input := subscription()
			input.Trigger = &domain.AutomationTrigger{Kind: "event", Source: reader.Describe().ID, Scope: "host", Match: "all"}
			sub, err := svc.Create(ctx, input)
			require.NoError(t, err)
			require.NoError(t, svc.collectEvents(ctx, now))
			queue := func(key string) *domain.AutomationRun {
				a, err := svc.Create(ctx, intentInput())
				require.NoError(t, err)
				result, err := svc.Control(ctx, key, domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: a.ID, ExpectedRevision: 1})
				require.NoError(t, err)
				return result.Run
			}
			deleted := queue("deleted")
			if !newest {
				queue("retained")
			}
			require.NoError(t, svc.Delete(ctx, deleted.AutomationID))
			_, found, err := st.GetAutomationRun(ctx, deleted.ID)
			require.NoError(t, err)
			require.False(t, found)
			require.NoError(t, svc.collectEvents(ctx, now))
			runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: sub.ID})
			require.NoError(t, err)
			want := 1
			if !newest {
				want++
			}
			require.Len(t, runs.Items, want)
			event := runs.Items[want-1].Event
			require.Equal(t, string(deleted.ID), event.ID)
			require.Equal(t, "manual", *event.Fields["source"].Text)
			require.Equal(t, []domain.AutomationID{deleted.AutomationID}, event.Origin)
			page, err := st.AutomationRunEvents(ctx, 0, 100)
			require.NoError(t, err)
			for _, row := range page {
				require.NotEqual(t, deleted.ID, row.ID)
			}
		})
	}
}

func TestAutomationEventEmptyFiltersNoOp(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	reader := &eventReader{page: domain.EventPage{NextCursor: "head"}}
	svc := New(Deps{Store: st, Readers: []EventReader{reader}, Agents: testScheduledAgents{}})
	input := subscription()
	input.Trigger.Filters = []domain.EventPredicate{}
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, svc.collectEvents(ctx, now))
	pos, _, err := st.AutomationSourcePosition(ctx, reader.Describe().Stream())
	require.NoError(t, err)
	reader.page = domain.EventPage{NextCursor: "after", Events: []domain.SourceEvent{sample("one")}}
	require.NoError(t, st.CommitAutomationPage(ctx, reader.Describe(), pos, reader.page, "", now))
	patch := *input.Trigger
	patch.Filters = []domain.EventPredicate{}
	saved, err := svc.Update(ctx, a.ID, UpdateInput{Trigger: &patch, RequestID: "unchanged", ExpectedRevision: &a.Revision})
	require.NoError(t, err)
	require.Equal(t, a.Revision, saved.Revision)
	for range 2 {
		require.NoError(t, svc.collectEvents(ctx, now))
	}
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.Equal(t, "one", runs.Items[0].Event.ID)
}

func TestAutomationEventBaselineBudget(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	r := &eventReader{page: domain.EventPage{NextCursor: "head"}}
	svc := New(Deps{Store: st, Readers: []EventReader{r}, Agents: testScheduledAgents{}})
	now := time.Now().UTC()
	var ids []domain.AutomationID
	for i := range 3 {
		input := subscription()
		input.RequestID = fmt.Sprintf("create-%d", i)
		input.Enabled = new(false)
		a, err := svc.Create(ctx, input)
		require.NoError(t, err)
		_, err = svc.Update(ctx, a.ID, UpdateInput{RequestID: fmt.Sprintf("resume-%d", i), ExpectedRevision: &a.Revision, Enabled: new(true)})
		require.NoError(t, err)
		ids = append(ids, a.ID)
	}
	for i := range pageLimit {
		r.page.Events = append(r.page.Events, sample(fmt.Sprint(i)))
	}
	for _, want := range []int{checkLimit, 3 * pageLimit} {
		require.NoError(t, svc.collectEvents(ctx, now))
		total := 0
		for _, id := range ids {
			checks, _, err := svc.Checks(ctx, id, 0, 100)
			require.NoError(t, err)
			total += len(checks)
			for _, c := range checks {
				require.Equal(t, "baseline", c.Reason)
				require.Empty(t, c.RunID)
			}
			runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: id})
			require.NoError(t, err)
			require.Empty(t, runs.Items)
		}
		require.Equal(t, want, total)
	}
	require.Len(t, r.cursors, 1)
}

func TestAutomationTaskCompletionFullArchivedTarget(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "target", Path: t.TempDir(), RegisteredAt: now}))
	reader := automations.TaskCompletions{Scope: domain.StandaloneTaskScope, Store: st}
	spec := reader.Describe()
	svc := New(Deps{Store: st, Readers: []EventReader{reader}})
	subscribe := func(id domain.AutomationID, target string, project domain.ProjectID) {
		t.Helper()
		_, err := st.CreateAutomation(ctx, domain.Automation{
			ID: id, Target: target, ProjectID: project, Kind: domain.KindWorker, Harness: domain.HarnessCodex,
			DisplayName: "Report", Prompt: "Summarize", ApprovalMode: domain.PermissionModeDefault, Enabled: true, CreatedAt: now, UpdatedAt: now,
			Trigger: &domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: spec.Scope, Permission: spec.Permission, Match: "all"},
		})
		require.NoError(t, err)
	}
	seq := 0
	deliver := func(count int) {
		t.Helper()
		pos, active, err := st.AutomationSourcePosition(ctx, spec.Stream())
		require.NoError(t, err)
		require.True(t, active, "a pending check blocked the entire stream")
		page := domain.EventPage{}
		for range count {
			seq++
			sample := spec.Examples[0]
			sample.Sequence = int64(seq)
			sample.ID = fmt.Sprintf("task-%d:1", seq)
			page.Events = append(page.Events, sample)
		}
		page.NextCursor = fmt.Sprint(seq)
		require.NoError(t, st.CommitAutomationPage(ctx, spec, pos, page, "", now))
		require.NoError(t, svc.collectEvents(ctx, now))
	}
	subscribe("blocked", domain.AutomationWorktree, "target")
	for range eventQueueLimit / pageLimit {
		deliver(pageLimit)
	}
	subscribe("healthy", domain.AutomationStandalone, "")
	deliver(1)
	_, active, err := st.AutomationSourcePosition(ctx, spec.Stream())
	require.NoError(t, err)
	require.False(t, active)
	archived, err := st.ArchiveProject(ctx, "target", now)
	require.NoError(t, err)
	require.True(t, archived)
	require.NoError(t, svc.collectEvents(ctx, now))
	deliver(1)
	checks, _, err := svc.Checks(ctx, "blocked", 0, 2)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	for _, check := range checks {
		require.Equal(t, "paused", check.Reason)
		require.Empty(t, check.RunID)
	}
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: "healthy"})
	require.NoError(t, err)
	require.Len(t, runs.Items, 2)
	require.Equal(t, fmt.Sprintf("task-%d:1", seq), runs.Items[0].Event.ID)
}

func TestAutomationRunSubscriberJoiningBetweenPages(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	reader := automations.RunEvents{Store: st}
	svc := New(Deps{Store: st, Readers: []EventReader{reader}, Agents: testScheduledAgents{}})
	subscribe := func(key string) domain.Automation {
		input := subscription()
		input.RequestID = key
		input.Trigger = &domain.AutomationTrigger{Kind: "event", Source: reader.Describe().ID, Scope: "host", Match: "all"}
		a, err := svc.Create(ctx, input)
		require.NoError(t, err)
		return a
	}
	// Own-origin checks keep the first subscriber from generating more runs.
	first := subscribe("first")
	collect := func() { require.NoError(t, svc.collectEvents(ctx, time.Now().UTC())) }
	manual := func(key string) domain.AutomationRunID {
		result, err := svc.Control(ctx, key, domain.AutomationControl{Action: domain.AutomationRunNow, AutomationID: first.ID, ExpectedRevision: first.Revision})
		require.NoError(t, err)
		return result.Run.ID
	}
	collect()
	for i := range pageLimit {
		manual(fmt.Sprintf("backlog-%d", i))
	}
	last := manual("last")
	collect()
	late := subscribe("late")
	collect()
	fresh := manual("fresh")
	collect()
	checks, _, err := svc.Checks(ctx, late.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 2)
	require.Equal(t, string(last), checks[1].EventID)
	require.Equal(t, "baseline", checks[1].Reason)
	require.Equal(t, string(fresh), checks[0].EventID)
	require.Equal(t, "matched", checks[0].Reason)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: late.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.Equal(t, string(fresh), runs.Items[0].Event.ID)
}

func TestAOMergeRuleRequiresAttributionEvenForMatchAny(t *testing.T) {
	const scope = "github.com/acme/widgets"
	lookup := func(scope string) EventReader { return automations.AOMerges{Scope: scope} }
	svc := New(Deps{MergeReader: lookup})
	spec := lookup(scope).Describe()
	trigger := domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: scope, Permission: spec.Permission, Match: "any",
		Filters: []domain.EventPredicate{{Field: "targetBranch", Operator: "equals", Value: domain.EventValue{Text: new("main")}}}}
	samples := spec.Examples
	missing := lookup(scope).Describe().Examples[0]
	delete(missing.Fields, "mergeCommit")
	other := lookup("github.com/acme/other").Describe().Examples[0]
	recursive := lookup(scope).Describe().Examples[0]
	recursive.Origin = []domain.AutomationID{"other"}
	decisions, err := svc.PreviewEvents(trigger, "notes", append(samples, missing, other, recursive))
	require.NoError(t, err)
	require.Equal(t, []domain.EventDecision{
		{Matched: true, Reason: "matched"}, {Reason: "required"}, {Reason: "filter"}, {Reason: "uncertain"},
		{Reason: "required"}, {Reason: "required"}, {Reason: "origin"},
	}, decisions)
	scrubbed := samples[0]
	scrubbed.BranchDigest = domain.WorkflowBranchDigest("main")
	scrubbed.Fields["targetBranch"] = domain.EventValue{Text: new("[redacted]")}
	require.True(t, decide(spec, trigger, "notes", scrubbed).Matched)
	trigger.Filters[0].Value.Text = new("[redacted]")
	require.False(t, decide(spec, trigger, "notes", scrubbed).Matched)
	trigger.Permission = "automation.task-completions.read"
	_, err = svc.PreviewEvents(trigger, "notes", samples)
	require.Error(t, err)
}

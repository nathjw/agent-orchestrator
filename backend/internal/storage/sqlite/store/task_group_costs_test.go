package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

type costProbe struct {
	*sql.DB
	reads int
}

func (p *costProbe) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	p.reads++
	return p.DB.QueryContext(ctx, q, args...)
}
func (p *costProbe) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	p.reads++
	return p.DB.QueryRowContext(ctx, q, args...)
}

func TestTaskGroupCostsLifetime(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, err := sqlitetest.Open(dir)
	mustNoError(t, err)
	defer func() { _ = s.Close() }()
	const p = "release"
	seedProject(t, s, p)
	first, second := testGroup(t, s, p, "A"), testGroup(t, s, p, "B")
	mustNoError(t, s.EnsureWorkQueue(ctx, p, "lane-a", testNow))
	item := queueItem(t, s, p, "queued", "lane-a")
	item.TaskGroupChange = &first
	mustNoError(t, s.EditWorkQueueItem(ctx, item))
	detail := func(g domain.TaskGroupRef, n int, amount float64) domain.TaskGroupCost {
		t.Helper()
		costs, err := s.TaskGroupCosts(ctx, p, g.ID)
		if err != nil || len(costs) != 1 || costs[0].GroupID != g.ID || costs[0].TaskCount != n || len(costs[0].Tasks) != n || costs[0].ReportedCostUSD == nil || math.Abs(*costs[0].ReportedCostUSD-amount) > 1e-9 {
			t.Fatalf("want %d tasks, $%v, got %+v, %v", n, amount, costs, err)
		}
		return costs[0]
	}
	detail(first, 0, 0)
	create := func(r domain.SessionRecord) domain.SessionRecord {
		t.Helper()
		rec, err := s.CreateSession(ctx, r)
		mustNoError(t, err)
		return rec
	}
	lead := sampleRecord(p)
	limit := int64(12)
	lead.MaxCostUSD = &limit
	lead.DisplayName = "API"
	a := create(lead)
	helper := sampleRecord(p)
	helper.Kind, helper.TaskParentID = domain.KindTaskAgent, a.ID
	child := create(helper)
	orchestrator := sampleRecord(p)
	orchestrator.Kind = domain.KindOrchestrator
	other := create(orchestrator)
	sample := 0
	add := func(r domain.SessionRecord, native string, amount float64, currency string, reported bool) {
		t.Helper()
		conv := string(r.ID)
		sample++
		mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{
			ID: fmt.Sprint(sample), ConversationID: conv, Owner: domain.SessionConversationOwner(r.ID), BranchID: native, Harness: r.Harness,
			ControllerGeneration: "new", SampledAt: testNow.Add(time.Duration(sample) * time.Second), SourceEpoch: fmt.Sprint(sample), EpochKnown: true,
			CostReported: reported, Usage: domain.ConversationUsage{Cost: &amount, Currency: currency}}))
	}
	conversation := func(r domain.SessionRecord) {
		_, err := s.CreateConversation(ctx, string(r.ID), domain.ConversationScopeSession, p, r.ID, testNow)
		mustNoError(t, err)
	}
	for _, r := range []domain.SessionRecord{a, child, other} {
		conversation(r)
	}
	add(other, "same", 100, "USD", true)
	add(a, "same", 2, "USD", true)
	add(a, "same", 5, "USD", true)
	add(a, "same", 100, "USD", false)
	add(a, "same", 100, "EUR", true)
	add(child, "same", 3, "USD", true)
	mustNoError(t, s.SetTaskAgentState(ctx, child.ID, false, true, testNow))
	for i, slot := range []string{"", "support"} {
		r := domain.Review{ID: fmt.Sprint("review", i), Slot: slot, SessionID: a.ID, ProjectID: p, Harness: domain.ReviewerOpenCode, AgentSessionID: "round-" + fmt.Sprint(i), CreatedAt: testNow, UpdatedAt: testNow}
		mustNoError(t, s.UpsertReview(ctx, r))
		c, err := s.CreateReviewConversation(ctx, "chat"+slot, r.ID, p, a.ID, testNow)
		mustNoError(t, err)
		cost := 1.0
		mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: "round" + slot, ConversationID: c.ID, Owner: domain.ReviewConversationOwner(r.ID), BranchID: r.AgentSessionID, Harness: domain.HarnessOpenCode, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}))
	}
	bindings, err := s.ListReviewUsageBindings(ctx, 0, 10)
	if err != nil || len(bindings) != 2 {
		t.Fatal(bindings, err)
	}
	for _, b := range bindings {
		mustNoError(t, s.ApplyReviewReportedCosts(ctx, b.ID, 1, []domain.ReviewReportedCost{{EventKey: "same", CostNanos: 1000000000}}))
	}
	mustNoError(t, s.SetTaskGroup(ctx, p, a.ID, 0, first))
	detail(first, 1, 10)
	rec := sampleRecord(p)
	rec.ClientRequestID = domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(item.ID))
	rec.ClientRequestHash = "hash"
	rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: first, SavedAssignment: true}
	b, fresh, err := s.CreateClientRequestSession(ctx, rec)
	if err != nil || !fresh {
		t.Fatal(err)
	}
	conversation(b)
	add(b, "same", 500, "USD", false)
	if d := detail(first, 2, 10); d.ReportingTaskCount != 1 || d.Tasks[1].ReportedCostUSD != nil {
		t.Fatalf("unknown spend: %+v", d)
	}
	add(b, "same", 7, "USD", true)
	add(a, "same", 5, "USD", true)
	if replay, fresh, err := s.CreateClientRequestSession(ctx, rec); err != nil || fresh || replay.ID != b.ID {
		t.Fatal(replay.ID, fresh, err)
	}
	d := detail(first, 2, 17)
	if d.Tasks[0].TaskID != a.ID || d.Tasks[0].DisplayName != "API" || *d.Tasks[0].ReportedCostUSD != 10 || *d.Tasks[1].ReportedCostUSD != 7 {
		t.Fatal(d)
	}
	budget, err := s.TaskCostLimit(ctx, a.ID)
	if err != nil || budget.ReportedCostUSD != 10 || budget.Reached || *budget.MaxCostUSD != 12 {
		t.Fatal(budget, err)
	}
	for _, command := range []domain.TaskCommand{domain.TaskHold, domain.TaskReleaseHold, domain.TaskStopAndArchive} {
		b = transitionTaskFixture(t, s, b, command)
		detail(first, 2, 17)
	}
	mustNoError(t, s.Close())
	s, err = sqlite.Open(dir)
	mustNoError(t, err)
	if !detail(first, 2, 17).Tasks[1].Archived {
		t.Fatal("archive missing")
	}
	transitionTaskFixture(t, s, b, domain.TaskRestore)
	detail(first, 2, 17)
	mustNoError(t, s.SetHarnessCostSetting(ctx, domain.HarnessOpenCode, false))
	if h := detail(first, 2, 15).Tasks[0].ExcludedHarnesses; len(h) != 1 || h[0] != "opencode" {
		t.Fatal(h)
	}
	mustNoError(t, s.SetHarnessCostSetting(ctx, domain.HarnessOpenCode, true))
	mustNoError(t, s.SetTaskGroup(ctx, p, b.ID, 1, second))
	detail(first, 1, 10)
	detail(second, 1, 7)
	mustNoError(t, s.SetHarnessCostSetting(ctx, domain.HarnessClaudeCode, false))
	unknown, err := s.TaskGroupCosts(ctx, p, second.ID)
	if err != nil || unknown[0].ReportedCostUSD != nil {
		t.Fatal(unknown, err)
	}
	mustNoError(t, s.SetHarnessCostSetting(ctx, domain.HarnessClaudeCode, true))
	mustNoError(t, s.SetTaskGroup(ctx, p, b.ID, 2, domain.TaskGroupRef{}))
	detail(second, 0, 0)
	for i := range 30 {
		group := testGroup(t, s, p, fmt.Sprintf("other-%d", i))
		r := sampleRecord(p)
		r.InitialTaskGroup = &domain.TaskGroupLaunch{Group: group}
		create(r)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	mustNoError(t, err)
	defer db.Close()
	probe := &costProbe{DB: db}
	summary, err := store.TaskGroupCostsForTest(ctx, gen.New(probe), p, "")
	if err != nil || len(summary) != 32 || summary[0].Tasks != nil || *summary[0].ReportedCostUSD != 10 || probe.reads > 8 {
		t.Fatalf("project summary: %d reads %+v %v", probe.reads, summary, err)
	}
	if _, err = db.Exec("DROP TABLE review_reported_cost_events"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.TaskGroupCosts(ctx, p, ""); err == nil || got != nil {
		t.Fatalf("failed source presented as spend: %+v %v", got, err)
	}
}

func TestTaskGroupCostsOverlappingChatAndTranscript(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	lead := seedUsageSession(t, s, domain.HarnessOpenCode)
	g := testGroup(t, s, lead.ProjectID, "Shared")
	mustNoError(t, s.SetTaskGroup(ctx, lead.ProjectID, lead.ID, 0, g))
	binding := mustUpsertUsageBinding(t, s, lead, testNow, domain.UsageBindingRecord{NativeRootID: "native", State: domain.UsageBindingActive})
	source := mustInsertUsageSource(t, s, testNow, domain.UsageSourceRecord{BindingID: binding.ID, Kind: domain.UsageSourceOpenCodeDB, NativeSessionID: "native", ArtifactPath: "/scratch/usage", State: domain.UsageSourcePending})
	event := usageEvent("reading", canonicalUsageTokens(100, 0, 100, 20))
	nanos := int64(3000000)
	event.Costs.PricingVersion = "opencode:reported"
	event.Costs.EstimatedCostNanos = &nanos
	mustNoError(t, s.ApplyUsageChunk(ctx, source.ID, 0, source.UpdatedAt, domain.SourceCursorState{ByteOffset: 10, State: domain.UsageSourceActive, UpdatedAt: testNow}, []domain.ModelUsageEvent{event}))
	other := sampleRecord(string(lead.ProjectID))
	other.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g}
	second, err := s.CreateSession(ctx, other)
	mustNoError(t, err)
	for i, r := range []domain.SessionRecord{lead, second} {
		c, err := s.CreateConversation(ctx, string(r.ID), domain.ConversationScopeSession, r.ProjectID, r.ID, testNow)
		mustNoError(t, err)
		cost := 0.004
		mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: fmt.Sprint(i), ConversationID: c.ID, Owner: domain.SessionConversationOwner(r.ID), BranchID: "native", Harness: r.Harness, SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}))
	}
	result, err := s.TaskGroupCosts(ctx, lead.ProjectID, g.ID)
	if err != nil || *result[0].ReportedCostUSD != 0.008 || *result[0].Tasks[0].ReportedCostUSD != 0.004 {
		t.Fatal(result, err)
	}
}

func TestTaskGroupCostExactDollarHold(t *testing.T) {
	s, lead, conv := seededChatConversation(t)
	ctx := t.Context()
	group := testGroup(t, s, lead.ProjectID, "Boundary")
	mustNoError(t, s.SetTaskGroup(ctx, lead.ProjectID, lead.ID, 0, group))
	limit := int64(1)
	_, err := s.SetTaskCostLimit(ctx, lead.ID, &limit)
	mustNoError(t, err)
	add := func(id, native string, usd float64) {
		t.Helper()
		mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{
			ID: id, ConversationID: conv.ID, Owner: domain.SessionConversationOwner(lead.ID),
			BranchID: native, Harness: lead.Harness, ControllerGeneration: "gen", SampledAt: testNow,
			CostReported: true, Usage: domain.ConversationUsage{Cost: &usd, Currency: "USD"},
		}))
	}
	check := func(want float64, held bool) {
		t.Helper()
		holds, err := s.ReconcileTaskCostLimits(ctx)
		mustNoError(t, err)
		budget, err := s.TaskCostLimit(ctx, lead.ID)
		mustNoError(t, err)
		if budget.ReportedCostUSD != want || budget.Reached != held || budget.StopPending != held || (len(holds) > 0) != held {
			t.Errorf("want $%.17g held=%t, got %+v with holds %+v", want, held, budget, holds)
		}
		groups, err := s.TaskGroupCosts(ctx, lead.ProjectID, group.ID)
		mustNoError(t, err)
		if *groups[0].ReportedCostUSD != want || *groups[0].Tasks[0].ReportedCostUSD != want {
			t.Errorf("want $%.17g, got group $%.17g and member $%.17g", want, *groups[0].ReportedCostUSD, *groups[0].Tasks[0].ReportedCostUSD)
		}
	}
	add("first", "a", 0.70)
	add("second", "b", 0.20)
	add("below", "c", 0.099999999)
	check(0.999999999, false)
	// The exact decimal sum here would round up to 1 as a float64.
	add("almost", "c", 0.09999999999999999)
	check(math.Nextafter(1, 0), false)
	add("exact", "c", 0.10)
	check(1, true)
}

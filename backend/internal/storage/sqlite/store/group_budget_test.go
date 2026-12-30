package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestGroupBudgetReviewerBreachAndRestart(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := sqlitetest.Open(dir)
	mustNoError(t, err)
	defer func() { _ = s.Close() }()
	const p = "shipping"
	seedProject(t, s, p)
	g := testGroup(t, s, p, "Release")
	other := testGroup(t, s, p, "Other")
	mustNoError(t, s.EnsureWorkQueue(ctx, p, "lane-a", testNow))
	for _, entry := range []struct {
		id  string
		ref domain.TaskGroupRef
	}{{"third", g}, {"fourth", other}} {
		item := queueItem(t, s, p, entry.id, "lane-a")
		item.TaskGroupChange = &entry.ref
		mustNoError(t, s.EditWorkQueueItem(ctx, item))
	}
	enableQueue(t, s, p)
	var seq int
	add := func(conv string, owner domain.ConversationOwner, amount float64) {
		seq++
		mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: fmt.Sprint(seq), ConversationID: conv, Owner: owner, Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen", SampledAt: testNow.Add(time.Duration(seq) * time.Second), CostReported: true, Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"}}))
	}
	create := func(cost float64) domain.SessionID {
		r := sampleRecord(p)
		r.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g}
		rec, err := s.CreateSession(ctx, r)
		mustNoError(t, err)
		c, err := s.CreateConversation(ctx, string(rec.ID), domain.ConversationScopeSession, p, rec.ID, testNow)
		mustNoError(t, err)
		add(c.ID, domain.SessionConversationOwner(rec.ID), cost)
		return rec.ID
	}
	a, b := create(29), create(20)
	agent := sampleRecord(p)
	agent.Kind, agent.TaskParentID = domain.KindTaskAgent, b
	child, err := s.CreateSession(ctx, agent)
	mustNoError(t, err)
	review := domain.Review{ID: "round", SessionID: a, ProjectID: p, Harness: domain.ReviewerClaudeCode, CreatedAt: testNow, UpdatedAt: testNow}
	mustNoError(t, s.UpsertReview(ctx, review))
	conv, err := s.CreateReviewConversation(ctx, "review", review.ID, p, a, testNow)
	mustNoError(t, err)
	cap := int64(50)
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &cap))
	if !errors.Is(s.SetTaskGroupLimit(ctx, p, g, nil), domain.ErrTaskGroupConflict) {
		t.Fatal("stale change accepted")
	}
	snapshot := func() domain.TaskGroupCost {
		t.Helper()
		costs, err := s.TaskGroupCosts(ctx, p, g.ID)
		mustNoError(t, err)
		g.Revision = costs[0].Revision
		return costs[0]
	}
	if cost := snapshot(); cost.Reached || *cost.ReportedCostUSD != 49 {
		t.Fatal(cost)
	}
	if !errors.Is(s.SetTaskGroup(ctx, p, a, 1, other), domain.ErrTaskGroupBudget) {
		t.Fatal("charged task escaped")
	}
	for range 2 {
		add(conv.ID, domain.ReviewConversationOwner(review.ID), 1)
	}
	if cost := snapshot(); !cost.Reached || cost.PendingStops != 2 || *cost.ReportedCostUSD != 50 {
		t.Fatal(cost)
	}
	for _, id := range []domain.SessionID{a, b, child.ID} {
		rec, _, err := s.GetSession(ctx, id)
		mustNoError(t, err)
		individual, err := s.TaskCostLimit(ctx, id)
		mustNoError(t, err)
		if !rec.ExecutionBlocked() || individual.Reached || !individual.GroupReached {
			t.Fatal("bad effective hold", id, individual)
		}
	}
	if _, err = s.CreateSession(ctx, agent); !errors.Is(err, domain.ErrTaskCostLimitReached) {
		t.Fatal("helper admitted", err)
	}
	r := sampleRecord(p)
	r.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g, SavedAssignment: true}
	if _, err = s.CreateSession(ctx, r); !errors.Is(err, domain.ErrTaskGroupBudget) {
		t.Fatal("root admitted", err)
	}
	if got, ok, err := s.ClaimWorkQueueItem(ctx, p, "launch", "dispatch", testNow); err != nil || !ok || got.ID != "fourth" {
		t.Fatal("unrelated item starved", got.ID, err)
	}
	if item := readQueueItem(t, s, "third"); item.State != "pending" || item.Attempt != "" {
		t.Fatal(item)
	}
	writer := notify.New(notify.Deps{Store: s})
	mustNoError(t, writer.Notify(ctx, ports.NotificationIntent{Type: domain.NotificationNeedsInput, SessionID: b, ProjectID: p, SourceKey: "other"}))
	slow := make(chan struct{})
	stopped := make(chan struct{})
	svc := &taskbudget.Service{Store: s, Notifications: writer, Stop: func(ctx context.Context, id domain.SessionID) error {
		if id == a {
			<-slow
			return errors.New("runtime ownership unknown")
		}
		close(stopped)
		return nil
	}}
	mustNoError(t, svc.Reconcile(ctx))
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked behind slow task")
	}
	close(slow)
	if svc.Wait(ctx) == nil {
		t.Fatal("unknown stop accepted")
	}
	if cost := snapshot(); cost.PendingStops != 1 {
		t.Fatal(cost)
	}
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, nil))
	if cost := snapshot(); !cost.Reached || cost.PendingStops != 1 {
		t.Fatal("early release", cost)
	}
	if n, err := s.CountUnresolvedNotifications(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	mustNoError(t, s.Close())
	s, err = sqlite.Open(dir)
	mustNoError(t, err)
	calls := 0
	svc = &taskbudget.Service{Store: s, Notifications: notify.New(notify.Deps{Store: s}), Stop: func(_ context.Context, id domain.SessionID) error {
		calls++
		if id != a {
			t.Error("duplicate shutdown", id)
		}
		return nil
	}}
	for range 3 {
		mustNoError(t, svc.Reconcile(ctx))
		mustNoError(t, svc.Wait(ctx))
	}
	if cost := snapshot(); cost.Reached || cost.PendingStops != 0 || !cost.ResumeRequired || calls != 1 {
		t.Fatal(cost, calls)
	}
	if n, err := s.CountUnresolvedNotifications(ctx); err != nil || n != 1 {
		t.Fatal("unrelated notice lost", n, err)
	}
	if blocked, err := s.TaskAgentInputBlocked(ctx, child.ID); err != nil || !blocked {
		t.Fatal("policy edit admitted work", err)
	}
	mustNoError(t, s.ResumeTaskGroup(ctx, p, g))
	if blocked, err := s.TaskAgentInputBlocked(ctx, child.ID); err != nil || blocked {
		t.Fatal("explicit release failed", err)
	}
}

func TestGroupBudgetOverlappingAndStaleConfirmation(t *testing.T) {
	for _, groupFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(groupFirst), func(t *testing.T) {
			ctx := t.Context()
			s, p := queueFixture(t)
			g := testGroup(t, s, p, "release")
			rec := sampleRecord(string(p))
			rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g}
			lead, err := s.CreateSession(ctx, rec)
			mustNoError(t, err)
			zero := int64(0)
			mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &zero))
			_, err = s.SetTaskCostLimit(ctx, lead.ID, &zero)
			mustNoError(t, err)
			old, err := s.TaskCostLimit(ctx, lead.ID)
			mustNoError(t, err)
			calls := 0
			svc := taskbudget.Service{Store: s, Stop: func(context.Context, domain.SessionID) error { calls++; return nil }}
			mustNoError(t, svc.Reconcile(ctx))
			mustNoError(t, svc.Wait(ctx))
			if calls != 1 {
				t.Fatal("overlapping stops", calls)
			}
			ref := func() domain.TaskGroupRef {
				costs, err := s.TaskGroupCosts(ctx, p, g.ID)
				mustNoError(t, err)
				g.Revision = costs[0].Revision
				return g
			}
			for _, group := range []bool{groupFirst, !groupFirst} {
				if group {
					mustNoError(t, s.SetTaskGroupLimit(ctx, p, ref(), nil))
					mustNoError(t, s.ResumeTaskGroup(ctx, p, ref()))
				} else {
					_, err = s.SetTaskCostLimit(ctx, lead.ID, nil)
					mustNoError(t, err)
				}
				held, err := s.TaskAgentInputBlocked(ctx, lead.ID)
				if err != nil || held != (group == groupFirst) {
					t.Fatal("incorrect effective hold", held, err)
				}
			}
			mustNoError(t, s.SetTaskGroupLimit(ctx, p, ref(), &zero))
			mustNoError(t, s.ConfirmTaskCostStop(ctx, old))
			costs, err := s.TaskGroupCosts(ctx, p, g.ID)
			if err != nil || costs[0].PendingStops != 1 {
				t.Fatal("stale confirmation", costs, err)
			}
		})
	}
}

func TestGroupBudgetAttachmentAndCounting(t *testing.T) {
	s, lead, conv := seededChatConversation(t)
	ctx, p := t.Context(), lead.ProjectID
	g := testGroup(t, s, p, "limited")
	amount := 12.0
	mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: "reported", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(lead.ID), Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"}}))
	limit := int64(10)
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &limit))
	g.Revision++
	preview, err := s.PreviewTaskGroup(ctx, p, g.ID, lead.ID)
	if err != nil || preview.ProjectedUSD != 12 || preview.TaskUSD != 12 || !preview.WouldHold {
		t.Fatal(preview, err)
	}
	mustNoError(t, s.SetHarnessCostSetting(ctx, domain.HarnessClaudeCode, false))
	mustNoError(t, s.SetTaskGroup(ctx, p, lead.ID, 0, g))
	if held, err := s.TaskAgentInputBlocked(ctx, lead.ID); err != nil || held {
		t.Fatal("excluded usage held", err)
	}
	mustNoError(t, s.SetHarnessCostSetting(ctx, domain.HarnessClaudeCode, true))
	if held, err := s.TaskAgentInputBlocked(ctx, lead.ID); err != nil || !held {
		t.Fatal("settings did not breach", err)
	}
}

func TestGroupBudgetRacesClaim(t *testing.T) {
	s, p := queueFixture(t)
	ctx := t.Context()
	g := testGroup(t, s, p, "zero")
	item := queueItem(t, s, p, "first", "lane-a")
	item.TaskGroupChange = &g
	mustNoError(t, s.EditWorkQueueItem(ctx, item))
	enableQueue(t, s, p)
	zero := int64(0)
	start, done := make(chan struct{}), make(chan error, 2)
	go func() { <-start; done <- s.SetTaskGroupLimit(ctx, p, g, &zero) }()
	go func() {
		<-start
		_, _, err := s.ClaimWorkQueueItem(ctx, p, "attempt", "dispatch", testNow)
		done <- err
	}()
	close(start)
	mustNoError(t, <-done)
	mustNoError(t, <-done)
	got := readQueueItem(t, s, item.ID)
	if got.RuntimeFailures != 0 || got.State != "pending" && (got.Phase != "paused" || got.Attempt != "attempt") {
		t.Fatal(got)
	}
	if held, err := s.QueueBudgetBlocked(ctx, item.ID); err != nil || !held {
		t.Fatal("dispatch race lost", err)
	}
	if _, ok, err := s.ClaimWorkQueueItem(ctx, p, "next", "next", testNow); err != nil || ok {
		t.Fatal("duplicate claim", err)
	}
}

func TestGroupBudgetProtectsArchiveAndRechecksAttachment(t *testing.T) {
	s, lead, conv := seededChatConversation(t)
	ctx, p := t.Context(), lead.ProjectID
	g := testGroup(t, s, p, "archive")
	limit := int64(50)
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &limit))
	g.Revision++
	preview, err := s.PreviewTaskGroup(ctx, p, g.ID, lead.ID)
	if err != nil || preview.WouldHold {
		t.Fatal(preview, err)
	}
	amount := 51.0
	mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: "late", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(lead.ID), Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"}}))
	archived := transitionTaskFixture(t, s, lead, domain.TaskStopAndArchive)
	mustNoError(t, s.SetTaskGroup(ctx, p, lead.ID, 0, g))
	costs, err := s.TaskGroupCosts(ctx, p, g.ID)
	if err != nil || !costs[0].Reached || !costs[0].Tasks[0].Archived {
		t.Fatal(costs, err)
	}
	receipt, err := s.ShutdownBudget(ctx, lead.ID)
	mustNoError(t, err)
	mustNoError(t, s.ConfirmTaskCostStop(ctx, receipt))
	g.Revision = costs[0].Revision
	limit = 100
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &limit))
	costs, err = s.TaskGroupCosts(ctx, p, g.ID)
	mustNoError(t, err)
	g.Revision = costs[0].Revision
	mustNoError(t, s.ResumeTaskGroup(ctx, p, g))
	if removed, err := s.DeleteTerminatedSession(ctx, lead.ID); removed || !errors.Is(err, domain.ErrTaskGroupBudget) {
		t.Fatal("erased protected charges", removed, err)
	}
	transitionTaskFixture(t, s, archived, domain.TaskRestore)
	costs, err = s.TaskGroupCosts(ctx, p, g.ID)
	if err != nil || *costs[0].ReportedCostUSD != 51 {
		t.Fatal(costs, err)
	}
}

func TestGroupBudgetAfterSpawnBeforeBinding(t *testing.T) {
	ctx := t.Context()
	s, p := queueFixture(t)
	g := testGroup(t, s, p, "pre-bind")
	i := queueItem(t, s, p, "unbound", "lane-a")
	enableQueue(t, s, p)
	if _, ok, err := s.ClaimWorkQueueItem(ctx, p, "one", "dispatch", testNow); err != nil || !ok {
		t.Fatal(ok, err)
	}
	r := sampleRecord(string(p))
	r.ClientRequestID = "work:" + domain.WorkQueueLeadRequestID(i.ID)
	lead, err := s.CreateSession(ctx, r)
	mustNoError(t, err)
	mustNoError(t, s.SetTaskGroup(ctx, p, lead.ID, 0, g))
	zero := int64(0)
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &zero))
	if held, err := s.QueueBudgetBlocked(ctx, i.ID); err != nil || !held {
		t.Fatal("missed the unbound lead", err)
	}
	if current := readQueueItem(t, s, i.ID); current.Phase != "paused" || current.Attempt != "one" || current.RuntimeFailures != 0 {
		t.Fatal(current)
	}
}

func TestGroupBudgetUsageUnavailableStillStops(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	s, err := sqlitetest.Open(dir)
	mustNoError(t, err)
	defer s.Close()
	const p = "read-failure"
	seedProject(t, s, p)
	g := testGroup(t, s, p, "capped")
	rec := sampleRecord(p)
	rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g}
	lead, err := s.CreateSession(ctx, rec)
	mustNoError(t, err)
	zero := int64(0)
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &zero))
	g.Revision += 2
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, nil))

	// Lose the cost source after policy correction but before stop confirmation.
	db := openRawDB(t, dir)
	_, err = db.ExecContext(ctx, "ALTER TABLE harness_cost_settings RENAME TO unavailable_settings")
	mustNoError(t, err)
	calls := 0
	svc := taskbudget.Service{Store: s, Stop: func(context.Context, domain.SessionID) error { calls++; return nil }}
	for range 2 {
		if err := svc.Reconcile(ctx); err == nil {
			t.Fatal("missing usage source was ignored")
		}
		mustNoError(t, svc.Wait(ctx))
	}
	b, err := s.ShutdownBudget(ctx, lead.ID)
	if err != nil || calls != 1 || !b.GroupReached || b.GroupStopID != "" {
		t.Fatal("lost hold or shutdown", b, calls, err)
	}
	_, err = db.ExecContext(ctx, "ALTER TABLE unavailable_settings RENAME TO harness_cost_settings")
	mustNoError(t, err)
	mustNoError(t, svc.Reconcile(ctx))
	b, err = s.ShutdownBudget(ctx, lead.ID)
	if err != nil || b.GroupReached || !b.GroupResumeRequired {
		t.Fatal("recovery did not wait for a person", b, err)
	}
}

type budgetEvents struct{ events []domain.NotificationEvent }

func (p *budgetEvents) Publish(_ context.Context, event domain.NotificationEvent) error {
	p.events = append(p.events, event)
	return nil
}

func TestGroupBudgetResolutionPublished(t *testing.T) {
	for _, scanner := range []bool{false, true} {
		t.Run(fmt.Sprint("scanner=", scanner), func(t *testing.T) {
			s, p := queueFixture(t)
			ctx := t.Context()
			g := testGroup(t, s, p, "Notice")
			rec := sampleRecord(string(p))
			rec.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g}
			_, err := s.CreateSession(ctx, rec)
			mustNoError(t, err)
			zero := int64(0)
			mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &zero))
			pub := &budgetEvents{}
			// Let the scan finish its notification writes before the fake stop
			// returns. Otherwise stop confirmation can spend its 100 ms budget
			// waiting for the same SQLite writer under the race detector.
			var publishing sync.WaitGroup
			svc := taskbudget.Service{
				Store:         s,
				Notifications: notify.New(notify.Deps{Store: s, Publisher: pub}),
				Stop: func(context.Context, domain.SessionID) error {
					publishing.Wait()
					return nil
				},
			}
			scan := func() {
				t.Helper()
				publishing.Add(1)
				err := svc.Reconcile(ctx)
				publishing.Done()
				mustNoError(t, errors.Join(err, svc.Wait(ctx)))
			}
			if !scanner {
				scan()
			}
			costs, err := s.TaskGroupCosts(ctx, p, g.ID)
			mustNoError(t, err)
			g.Revision = costs[0].Revision
			mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, nil))
			scan()
			scan()
			scan()
			if len(pub.events) != 2 || pub.events[0].Kind != domain.NotificationCreated || pub.events[1].Kind != domain.NotificationResolved || pub.events[0].Record.ID != pub.events[1].Record.ID || !pub.events[1].Record.Resolved() {
				t.Fatalf("unexpected events: %+v", pub.events)
			}
		})
	}
}

func TestGroupBudgetSeedRollbackPreservesLateCharge(t *testing.T) {
	s, source, conv := seededChatConversation(t)
	ctx, p := t.Context(), source.ProjectID
	g := testGroup(t, s, p, "Feature")
	limit := int64(50)
	mustNoError(t, s.SetTaskGroupLimit(ctx, p, g, &limit))
	g.Revision++
	seed := sampleRecord(string(p))
	seed.Metadata = domain.SessionMetadata{}
	seed.InitialTaskGroup = &domain.TaskGroupLaunch{Group: g, IncludeTaskID: source.ID}
	row, err := s.CreateSession(ctx, seed)
	mustNoError(t, err)
	amount := 1.0
	mustNoError(t, s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{
		ID: "late", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(source.ID),
		Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true,
		Usage: domain.ConversationUsage{Cost: &amount, Currency: "USD"},
	}))
	if deleted, err := s.DeleteSession(ctx, row.ID); err != nil || !deleted {
		t.Fatal(deleted, err)
	}
	costs, err := s.TaskGroupCosts(ctx, p, g.ID)
	mustNoError(t, err)
	if costs[0].TaskCount != 1 || costs[0].Tasks[0].TaskID != source.ID || costs[0].ReportedCostUSD == nil || *costs[0].ReportedCostUSD != 1 {
		t.Fatal("source charge lost", costs)
	}
}

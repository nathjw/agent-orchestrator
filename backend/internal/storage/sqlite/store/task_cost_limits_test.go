package store_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/notify"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/taskbudget"
)

func TestTaskCostLimitEditSurvivesBriefContention(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "budget")
	lead, err := s.CreateSession(t.Context(), sampleRecord("budget"))
	if err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	holdTaskWriterBriefly(t, s, lead.ID)
	b, err := s.SetTaskCostLimit(t.Context(), lead.ID, &zero)
	if err != nil || !b.Reached || !b.StopPending {
		t.Fatalf("cost hold: %+v %v", b, err)
	}

	// The same contention must still fail under a shorter caller deadline.
	holdTaskWriterBriefly(t, s, lead.ID)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err = s.SetTaskCostLimit(ctx, lead.ID, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller deadline: %v", err)
	}
}

func TestTaskCostLimitAggregatesOwnersAndFencesExecution(t *testing.T) {
	s, lead, conv := seededChatConversation(t)
	ctx := t.Context()
	child := sampleRecord(string(lead.ProjectID))
	child.TaskParentID = lead.ID
	child.Kind = domain.KindTaskAgent
	child, err := s.CreateSession(ctx, child)
	if err != nil {
		t.Fatal(err)
	}
	childConv, err := s.CreateConversation(ctx, "child-conv", domain.ConversationScopeSession, lead.ProjectID, child.ID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetTaskAgentState(ctx, child.ID, false, true, testNow); err != nil {
		t.Fatal(err)
	}
	index := 0
	add := func(conversation string, owner domain.ConversationOwner, h domain.AgentHarness, cost float64, reported bool) {
		t.Helper()
		index++
		err := s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: fmt.Sprint(index), ConversationID: conversation, Owner: owner, Harness: h, ControllerGeneration: "gen", SampledAt: testNow.Add(time.Duration(index) * time.Second), CostReported: reported, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD", TotalTokens: 10000}})
		if err != nil {
			t.Fatal(err)
		}
	}
	add(conv.ID, domain.SessionConversationOwner(lead.ID), domain.HarnessClaudeCode, 1, true)
	add(conv.ID, domain.SessionConversationOwner(lead.ID), domain.HarnessClaudeCode, 2, true)
	add(conv.ID, domain.SessionConversationOwner(lead.ID), domain.HarnessClaudeCode, 99, false)
	add(childConv.ID, domain.SessionConversationOwner(child.ID), domain.HarnessOpenCodeV2, 3, true)
	r := domain.Review{ID: "reviewer", SessionID: lead.ID, ProjectID: lead.ProjectID, Harness: domain.ReviewerClaudeCode, CreatedAt: testNow, UpdatedAt: testNow}
	if err = s.UpsertReview(ctx, r); err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateReviewConversation(ctx, "review-conversation", r.ID, lead.ProjectID, lead.ID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		cost := 1.0
		if err = s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: fmt.Sprintf("round-%d", i), ConversationID: c.ID, Owner: domain.ReviewConversationOwner(r.ID), BranchID: fmt.Sprintf("native-round-%d", i), Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}); err != nil {
			t.Fatal(err)
		}
	}

	b, err := s.TaskCostLimit(ctx, lead.ID)
	if err != nil || b.ReportedCostUSD != 7 || b.MaxCostUSD != nil {
		t.Fatalf("unlimited %+v %v", b, err)
	}
	if err = s.SetHarnessCostSetting(ctx, domain.HarnessOpenCodeV2, false); err != nil {
		t.Fatal(err)
	}
	b, err = s.TaskCostLimit(ctx, lead.ID)
	if err != nil || b.ReportedCostUSD != 4 {
		t.Fatalf("excluded %+v %v", b, err)
	}
	if err = s.SetHarnessCostSetting(ctx, domain.HarnessOpenCodeV2, true); err != nil {
		t.Fatal(err)
	}
	limit := int64(7)
	b, err = s.SetTaskCostLimit(ctx, lead.ID, &limit)
	if err != nil || !b.Reached || !b.StopPending {
		t.Fatalf("at limit %+v %v", b, err)
	}
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		rec, _, err := s.GetSession(ctx, id)
		if err != nil || !rec.ExecutionBlocked() {
			t.Fatalf("not fenced %s %+v %v", id, rec, err)
		}
		blocked, err := s.TaskAgentInputBlocked(ctx, id)
		if err != nil || !blocked {
			t.Fatalf("input not fenced %s %v", id, err)
		}
	}
	another := sampleRecord(string(lead.ProjectID))
	another.TaskParentID = lead.ID
	if _, err = s.CreateSession(ctx, another); !errors.Is(err, domain.ErrTaskCostLimitReached) {
		t.Fatalf("new agent admitted: %v", err)
	}
	limit = 10
	b, err = s.SetTaskCostLimit(ctx, lead.ID, &limit)
	if err != nil || !b.Reached {
		t.Fatalf("pending stop lost hold %+v %v", b, err)
	}
	if err = s.ConfirmTaskCostStop(ctx, b); err != nil {
		t.Fatal(err)
	}
	b, err = s.SetTaskCostLimit(ctx, lead.ID, &limit)
	if err != nil || b.Reached || b.StopPending || b.ReportedCostUSD != 7 {
		t.Fatalf("raise %+v %v", b, err)
	}
	b, err = s.SetTaskCostLimit(ctx, lead.ID, nil)
	if err != nil || b.MaxCostUSD != nil {
		t.Fatalf("unlimited %+v %v", b, err)
	}
}

func TestTaskCostLimitShutdownRetryAndNotificationSurviveRestart(t *testing.T) {
	s, lead, conv := seededChatConversation(t)
	ctx := t.Context()
	limit := int64(1)
	if _, err := s.SetTaskCostLimit(ctx, lead.ID, &limit); err != nil {
		t.Fatal(err)
	}
	cost := 2.0
	if err := s.RecordConversationUsageSample(ctx, domain.ConversationUsageSample{ID: "cost", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(lead.ID), Harness: domain.HarnessClaudeCode, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}); err != nil {
		t.Fatal(err)
	}
	writer := notify.New(notify.Deps{Store: s})
	attempts := 0
	svc := &taskbudget.Service{Store: s, Notifications: writer, Stop: func(ctx context.Context, id domain.SessionID) error {
		attempts++
		r, _, err := s.GetSession(ctx, id)
		if err != nil || !r.ExecutionBlocked() {
			t.Fatalf("stop without fence: %+v %v", r, err)
		}
		return errors.New("unconfirmed stop")
	}}
	if err := errors.Join(svc.Reconcile(ctx), svc.Wait(ctx)); err == nil {
		t.Fatal("unconfirmed stop accepted")
	}
	if err := writer.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	count, err := s.CountUnresolvedNotifications(ctx)
	if err != nil || count != 1 {
		t.Fatalf("notification disappeared: %d %v", count, err)
	}
	svc = &taskbudget.Service{Store: s, Notifications: writer, Stop: func(context.Context, domain.SessionID) error { attempts++; return nil }}
	if err = errors.Join(svc.Reconcile(ctx), svc.Wait(ctx)); err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(svc.Reconcile(ctx), svc.Wait(ctx)); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("shutdown attempts %d", attempts)
	}
	b, err := s.TaskCostLimit(ctx, lead.ID)
	if err != nil || !b.Reached || b.StopPending {
		t.Fatalf("recovered budget %+v %v", b, err)
	}
	count, err = s.CountUnresolvedNotifications(ctx)
	if err != nil || count != 1 {
		t.Fatalf("duplicate notification %d %v", count, err)
	}
	// Ordinary activity resolution cannot dismiss the budget's required action.
	if err = writer.Resolve(ctx, ports.NotificationResolution{Type: domain.NotificationNeedsInput, SessionID: lead.ID}); err != nil {
		t.Fatal(err)
	}
	count, _ = s.CountUnresolvedNotifications(ctx)
	if count != 1 {
		t.Fatal("activity resolved cost hold")
	}
	if _, err = svc.Set(ctx, lead.ID, nil); err != nil {
		t.Fatal(err)
	}
	count, _ = s.CountUnresolvedNotifications(ctx)
	if count != 0 {
		t.Fatal("budget action did not resolve notification")
	}
}

func TestTaskCostLimitValidationAndCreation(t *testing.T) {
	for _, limit := range []int64{-1, 1_000_000_001} {
		if domain.ValidateMaxCost(&limit) == nil {
			t.Fatal("accepted invalid limit", limit)
		}
	}
	s := newTestStore(t)
	seedProject(t, s, "budget")
	rec := sampleRecord("budget")
	limit := int64(25)
	rec.MaxCostUSD = &limit
	lead, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.TaskCostLimit(t.Context(), lead.ID)
	if err != nil || b.MaxCostUSD == nil || *b.MaxCostUSD != limit {
		t.Fatalf("creation lost limit %+v %v", b, err)
	}
}

func TestTaskCostLimitCountsReportedTranscriptCostsOnly(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	now := testNow
	lead := seedUsageSession(t, s, domain.HarnessCodex)
	binding := mustUpsertUsageBinding(t, s, lead, now, domain.UsageBindingRecord{NativeRootID: "native", State: domain.UsageBindingActive})
	source := mustInsertUsageSource(t, s, now, domain.UsageSourceRecord{BindingID: binding.ID, Kind: domain.UsageSourceCodexRollout, NativeSessionID: "native", ArtifactPath: "/scratch/usage", State: domain.UsageSourcePending})
	tokens := canonicalUsageTokens(100, 0, 100, 20)
	events := []domain.ModelUsageEvent{}
	for i, version := range []string{"codex:reported", "catalog-v1", ""} {
		e := usageEvent(fmt.Sprint(i), tokens)
		e.Costs.PricingVersion = version
		if version != "" {
			cost := int64((i + 1) * 1_000_000_000)
			e.Costs.EstimatedCostNanos = &cost
		}
		events = append(events, e)
	}
	if err := s.ApplyUsageChunk(ctx, source.ID, 0, source.UpdatedAt, domain.SourceCursorState{ByteOffset: 10, State: domain.UsageSourceActive, UpdatedAt: now}, events); err != nil {
		t.Fatal(err)
	}
	b, err := s.TaskCostLimit(ctx, lead.ID)
	if err != nil || b.ReportedCostUSD != 1 {
		t.Fatalf("counted estimated/token-only usage %+v %v", b, err)
	}
	if err = s.SetHarnessCostSetting(ctx, domain.HarnessCodex, false); err != nil {
		t.Fatal(err)
	}
	b, err = s.TaskCostLimit(ctx, lead.ID)
	if err != nil || b.ReportedCostUSD != 0 {
		t.Fatalf("excluded transcript %+v %v", b, err)
	}
}

func TestTaskCostLimitPreparedTaskPromotionRetry(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "budget-prep")
	rec := sampleRecord("budget-prep")
	rec.IsTaskPreparation = true
	prep, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	limit := int64(25)
	rec.MaxCostUSD = &limit
	for i := range 2 {
		promoted, err := s.PromoteTaskPreparation(t.Context(), prep.ID, rec)
		if err != nil || promoted != (i == 0) {
			t.Fatalf("promotion %d: %t %v", i, promoted, err)
		}
	}
	b, err := s.TaskCostLimit(t.Context(), prep.ID)
	if err != nil || b.MaxCostUSD == nil || *b.MaxCostUSD != limit {
		t.Fatalf("promotion lost limit %+v %v", b, err)
	}
}

func TestTaskCostLimitBusyTaskDoesNotBlockOtherBudgets(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "budget-busy")
	create := func() domain.SessionRecord {
		r, err := s.CreateSession(t.Context(), sampleRecord("budget-busy"))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b, c := create(), create(), create()
	zero := int64(0)
	for _, id := range []domain.SessionID{a.ID, b.ID} {
		if _, err := s.SetTaskCostLimit(t.Context(), id, &zero); err != nil {
			t.Fatal(err)
		}
	}
	wf := taskWorkflow(t, s, a.ID)
	op, _, err := s.BeginTaskOperation(t.Context(), a.ID, "blocked-stop", domain.TaskStopAndArchive, "accepted", wf.Revision, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	op = advanceTask(t, s, op, domain.TaskOperationDraining)
	op = advanceTask(t, s, op, domain.TaskOperationStopping)
	advanceTask(t, s, op, domain.TaskOperationRecovery)
	entered := make(chan struct{})
	release := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	svc := &taskbudget.Service{Store: s, Stop: func(ctx context.Context, id domain.SessionID) error {
		if id != b.ID {
			return fmt.Errorf("unexpected stop %s", id)
		}
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}}
	if err := svc.Reconcile(ctx); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("busy task error not retained: %v", err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("busy task blocked healthy budget")
	}
	current, _, err := s.GetSession(t.Context(), b.ID)
	if err != nil || !current.ExecutionBlocked() {
		t.Fatalf("healthy budget not fenced: %+v %v", current, err)
	}
	edited := make(chan error, 1)
	go func() { limit := int64(20); _, err := svc.Set(ctx, c.ID, &limit); edited <- err }()
	select {
	case err := <-edited:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("unrelated edit blocked by shutdown")
	}
	cancelled, stopWaiting := context.WithCancel(ctx)
	stopWaiting()
	if _, err = svc.Set(cancelled, b.ID, &zero); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled edit did not leave the task lease: %v", err)
	}
	// Admission for the busy task must also return, rather than monopolizing a lock.
	if _, err = svc.Set(ctx, a.ID, &zero); !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatalf("busy edit: %v", err)
	}

	close(release)
	released = true
	if err := svc.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	budget, err := s.TaskCostLimit(t.Context(), b.ID)
	if err != nil || budget.StopPending || !budget.Reached {
		t.Fatalf("healthy task stop not confirmed: %+v %v", budget, err)
	}
}

type taskCostReceiptStore struct {
	taskbudget.Store
	confirmed chan domain.SessionID
}

func (s taskCostReceiptStore) ConfirmTaskCostStop(ctx context.Context, b domain.TaskCostLimit) error {
	if err := s.Store.ConfirmTaskCostStop(ctx, b); err != nil {
		return err
	}
	s.confirmed <- b.TaskID
	return nil
}

func TestTaskCostSlowShutdownDoesNotBlockOtherStopsOrNewBreaches(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "budget-slow")
	create := func() domain.SessionRecord {
		r, err := s.CreateSession(t.Context(), sampleRecord("budget-slow"))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	a, b, c := create(), create(), create()
	zero, one := int64(0), int64(1)
	for _, id := range []domain.SessionID{a.ID, b.ID} {
		if _, err := s.SetTaskCostLimit(t.Context(), id, &zero); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.SetTaskCostLimit(t.Context(), c.ID, &one); err != nil {
		t.Fatal(err)
	}
	conv, err := s.CreateConversation(t.Context(), "later-cost", domain.ConversationScopeSession, c.ProjectID, c.ID, testNow)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{}, 3)
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseA := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseA()
	stopped := make(chan domain.SessionID, 4)
	store := taskCostReceiptStore{Store: s, confirmed: make(chan domain.SessionID, 4)}
	svc := &taskbudget.Service{Store: store, Stop: func(_ context.Context, id domain.SessionID) error {
		if id == a.ID {
			entered <- struct{}{}
			<-release
		} else {
			stopped <- id
		}
		return nil
	}}
	t.Cleanup(func() {
		releaseA()
		joinCtx, stop := context.WithTimeout(context.Background(), time.Second)
		defer stop()
		if err := svc.Wait(joinCtx); err != nil {
			t.Error(err)
		}
	})
	scan := make(chan error, 1)
	go func() { scan <- svc.Reconcile(ctx) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("A never entered Stop")
	}
	// Wait for the real receipt write before issuing more queries. Polling the
	// full cost report competes with the write's 100 ms deadline under -race.
	checkStop := func(want domain.SessionID) {
		t.Helper()
		select {
		case id := <-stopped:
			if id != want {
				t.Fatalf("stopped %s, want %s", id, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("A shutdown blocked stop for %s", want)
		}
		select {
		case id := <-store.confirmed:
			if id != want {
				t.Fatalf("confirmed %s, want %s", id, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("stop receipt blocked for %s", want)
		}
		budget, err := s.ShutdownBudget(t.Context(), want)
		if err != nil || !budget.Reached || budget.StopPending {
			t.Fatalf("stop receipt for %s: %+v %v", want, budget, err)
		}
	}
	checkStop(b.ID)
	select {
	case err := <-scan:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("scan waited for A shutdown")
	}
	cost := 2.0
	if err = s.RecordConversationUsageSample(t.Context(), domain.ConversationUsageSample{ID: "later-cost", ConversationID: conv.ID, Owner: domain.SessionConversationOwner(c.ID), Harness: domain.HarnessCodex, ControllerGeneration: "gen", SampledAt: testNow, CostReported: true, Usage: domain.ConversationUsage{Cost: &cost, Currency: "USD"}}); err != nil {
		t.Fatal(err)
	}
	if err = svc.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	checkStop(c.ID)
	rec, _, err := s.GetSession(t.Context(), c.ID)
	if err != nil || !rec.ExecutionBlocked() {
		t.Fatalf("C was not fenced: %+v %v", rec, err)
	}
	select {
	case <-entered:
		t.Fatal("duplicate A shutdown dispatched")
	default:
	}
	cancel()
	if err := svc.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled join did not return: %v", err)
	}
	// A intentionally ignores cancellation, like a controller's detached close.
	// The scan must still return without inheriting that uninterruptible wait.
	cancelled := make(chan error, 1)
	go func() { cancelled <- svc.Reconcile(ctx) }()
	select {
	case err := <-cancelled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled scan result: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled scan waited for A shutdown")
	}
	releaseA()
	joinCtx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := svc.Wait(joinCtx); err != nil {
		t.Fatal(err)
	}
	held, err := s.TaskCostLimit(t.Context(), a.ID)
	if err != nil || !held.StopPending {
		t.Fatalf("cancelled shutdown lost durable recovery intent: %+v %v", held, err)
	}
}

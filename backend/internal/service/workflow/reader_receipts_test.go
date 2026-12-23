package workflow

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Interrupt after the host claimed a real published role. Tests choose how
// far the receiver got before losing the scheduler's acknowledgement.
func claimedReader(t *testing.T) (*harness, *Implementation, Claim) {
	t.Helper()
	h := fixture(t, implementation, false)
	host := livePlanning(h, "team.specification@1")
	host.scheduleReader = func(func() error) {}
	advanceLive(h, host)
	owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
	must(t, err)
	a, err := host.receiver(h.ctx, owner)
	must(t, err)
	v := h.view()
	if len(v.Commands) != 1 || v.Commands[0].Status != "claimed" {
		t.Fatal(v.Commands)
	}
	cmd := v.Commands[0]
	e, err := request(cmd)
	must(t, err)
	return h, a, Claim{Run: h.id, Version: v.Version, Effect: e, Generation: cmd.Generation}
}

func TestReaderRestartAfterAcceptance(t *testing.T) {
	var calls atomic.Int32
	testReaders(t, func(string, assignment) string { calls.Add(1); return `{"content":"accepted once"}` })
	h, a, c := claimedReader(t)
	if r := a.Execute(h.ctx, c); r.Issued == nil {
		t.Fatal(r)
	}
	if r := a.Execute(h.ctx, c); !r.Unknown {
		t.Fatal("same claim dispatched twice", r)
	}
	e := c.Effect
	for _, change := range []func(*flow.Effect){
		func(e *flow.Effect) { e.Path += "/another-call" },
		func(e *flow.Effect) { e.Name = "other" },
		func(e *flow.Effect) { e.Attempt++ },
		func(e *flow.Effect) { e.Key = "other" },
		func(e *flow.Effect) { e.Subjects = []flow.Subject{{Scope: "pr", Identity: "other-head"}} },
	} {
		wrong := e
		change(&wrong)
		if !a.lookupReader(h.ctx, wrong, "").Unknown {
			t.Fatal("accepted wrong identity")
		}
	}
	if !a.lookupReader(h.ctx, e, "wrong-pass").Unknown {
		t.Fatal("accepted wrong pass")
	}
	other := *a
	other.Run.ID = "wrong"
	if !other.lookupReader(h.ctx, e, "").Unknown {
		t.Fatal("accepted wrong run")
	}
	wrong := submission(h.id, e, a.Plan.Role(e.Name), `{"content":"other valid result"}`)
	if !errors.Is(h.finish(h.ctx, c, wrong), ErrStale) {
		t.Fatal("accepted unbound output")
	}
	duplicate := readerReply{Binding: a.readerBinding(e, ""), Output: readerOutput(a.lookupReader(h.ctx, e, "")), Payload: `{"content":"accepted once"}`}
	must(t, a.recordReader(h.ctx, e, "", &duplicate, readerUsage{}))
	duplicate.Payload = `{"content":"replacement"}`
	if !errors.Is(a.recordReader(h.ctx, e, "", &duplicate, readerUsage{}), ErrStale) {
		t.Fatal("conflict accepted")
	}
	h.restart()
	h.now = h.now.Add(lease + time.Second)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", "") // reconciliation needs no inference access
	host := liveHost(h, &observedSessions{}, &feedbackSink{}, &nativeLauncher{})
	advanceLive(h, host)
	v := h.view()
	if len(v.Commands) != 1 || v.Commands[0].Status != "gate" || calls.Load() != 1 {
		t.Fatalf("dispatches %d, pending %+v", calls.Load(), v.Commands)
	}
	ref := v.State.Replies[e.Key].Result.(flow.Ref)
	b, err := h.Artifact(h.ctx, h.id, ref.ID)
	must(t, err)
	if string(b) != "accepted once" {
		t.Fatal(string(b))
	}
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestReaderUnknownAndLateUsage(t *testing.T) {
	testReaders(t, func(string, assignment) string { t.Error("unexpected dispatch"); return "" })
	h, a, c := claimedReader(t)
	must(t, a.reserveReader(h.ctx, c, ""))
	g, err := h.Store.CreateTaskGroup(h.ctx, "project", "pilot", "pilot")
	must(t, err)
	ref := domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
	must(t, h.Store.SetTaskGroup(h.ctx, "project", h.id.Root, 0, ref))
	limit := int64(1)
	must(t, h.Store.SetTaskGroupLimit(h.ctx, "project", ref, &limit))
	_, err = h.Store.SetTaskCostLimit(h.ctx, h.id.Root, &limit)
	must(t, err)
	h.restart()
	a.Coordinator = h.Coordinator
	h.now = h.now.Add(lease + time.Second)
	for range 2 {
		must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	}
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	step := view.Steps[0]
	if step.Status != "inspection" || step.Usage == nil || step.Usage.USD != nil || step.Detail == "" {
		t.Fatal(step)
	}
	h.observe(Observation{Source: "cancel", Stop: "cancelled"})
	cost := 1.25
	usage := readerUsage{USD: &cost}
	for range 2 {
		must(t, a.recordReader(h.ctx, c.Effect, "", nil, usage))
	}
	cost = 2
	if !errors.Is(a.recordReader(h.ctx, c.Effect, "", nil, usage), ErrStale) {
		t.Fatal("replaced prior reading")
	}
	budget, err := h.Store.TaskCostLimit(h.ctx, h.id.Root)
	must(t, err)
	if !budget.Reached || !budget.GroupReached || budget.ReportedCostUSD != 1.25 {
		t.Fatal(budget)
	}
	costs, err := h.Store.TaskGroupCosts(h.ctx, "project", g.ID)
	must(t, err)
	if len(costs) != 1 || costs[0].ReportedCostUSD == nil || *costs[0].ReportedCostUSD != 1.25 {
		t.Fatal(costs)
	}
	if out := a.acceptReader(h.ctx, c.Effect, "", readerReply{Payload: `{"content":"late"}`}, readerUsage{}); out.Unknown {
		t.Fatal(out)
	}
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	if v := h.view(); len(v.Commands) != 0 || v.State.Results[c.Effect.Path] != nil {
		t.Fatal("late receipt advanced stopped run")
	}
}

func TestReaderInvalidUsageHold(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"bad"}}],"usage":{"cost_usd":1,"prompt_tokens":9,"completion_tokens":2}}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", u.Port())
	h, a, c := claimedReader(t)
	limit := int64(1)
	_, err := h.Store.SetTaskCostLimit(h.ctx, h.id.Root, &limit)
	must(t, err)
	must(t, h.perform(h.ctx, c, a))
	if ok, err := h.DispatchOne(h.ctx, h.id, a); ok || !errors.Is(err, domain.ErrTaskCostLimitReached) {
		t.Fatalf("retry bypassed spend hold %v %v", ok, err)
	}
	if calls.Load() != 1 {
		t.Fatal(calls.Load())
	}
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	usage := view.Steps[0].Usage
	if usage == nil || *usage.USD != 1 || *usage.Input != 9 || *usage.Output != 2 {
		t.Fatal(usage)
	}
	budget, err := h.Store.ShutdownBudget(h.ctx, h.id.Root)
	must(t, err)
	must(t, h.Store.ConfirmTaskCostStop(h.ctx, budget))
	_, err = h.Store.SetTaskCostLimit(h.ctx, h.id.Root, nil)
	must(t, err)
	ok, err := h.DispatchOne(h.ctx, h.id, a)
	must(t, err)
	if !ok || calls.Load() != 2 || len(h.view().State.Failures) == 0 {
		t.Fatal("invalid retry bound")
	}
	budget, err = h.Store.TaskCostLimit(h.ctx, h.id.Root)
	must(t, err)
	if budget.ReportedCostUSD != 2 {
		t.Fatal(budget)
	}
	must(t, h.Store.SetHarnessCostSetting(h.ctx, domain.AgentHarness("deepseek-harness"), false))
	budget, err = h.Store.TaskCostLimit(h.ctx, h.id.Root)
	must(t, err)
	if budget.ReportedCostUSD != 0 {
		t.Fatal(budget)
	}
}

func TestReaderCancelledBeforeDispatch(t *testing.T) {
	testReaders(t, func(string, assignment) string { t.Error("dispatch after cancellation"); return "" })
	h, a, c := claimedReader(t)
	ctx, cancel := context.WithCancel(h.ctx)
	cancel()
	if out := a.Execute(ctx, c); out.Value != nil || out.Failure == "" {
		t.Fatal(out)
	}
	h.observe(Observation{Source: "cancel", Stop: "cancelled"})
	if out := a.Execute(h.ctx, c); out.Value != nil || out.Failure == "" {
		t.Fatal(out)
	}
}

func TestReaderStopDuringExchange(t *testing.T) {
	started := make(chan struct{})
	released := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-r.Context().Done():
		case <-released:
		}
	}))
	defer srv.Close()
	defer close(released)
	u, _ := url.Parse(srv.URL)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", u.Port())
	h, a, c := claimedReader(t)
	ctx, cancel := context.WithTimeout(h.ctx, 10*time.Second)
	defer cancel()
	done := make(chan Result, 1)
	go func() { done <- a.Execute(ctx, c) }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("no exchange")
	}
	h.observe(Observation{Source: "cancel", Stop: "cancelled"})
	out := <-done
	if !out.Unknown || ctx.Err() != nil {
		t.Fatalf("stop did not interrupt inference %+v", out)
	}
	must(t, h.finish(h.ctx, c, out))
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	if calls.Load() != 1 || h.view().Commands[0].Status != "inspection" {
		t.Fatal("uncertain exchange replayed or settled")
	}
}

func TestReaderMissingChoiceIsNotRetryable(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(`{"usage":{"cost_usd":0}}`))
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", u.Port())
	h, a, c := claimedReader(t)
	must(t, h.perform(h.ctx, c, a))
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	step := view.Steps[0]
	if calls.Load() != 1 || step.Status != "inspection" || step.Usage == nil || step.Usage.USD == nil || *step.Usage.USD != 0 {
		t.Fatal(step)
	}
}

func readerWithSpendLimits(t *testing.T, response string) (*harness, *Implementation, Claim, *atomic.Int32) {
	t.Helper()
	calls := new(atomic.Int32)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", u.Port())
	h, a, c := claimedReader(t)
	g, err := h.Store.CreateTaskGroup(h.ctx, "project", "trial", "trial")
	must(t, err)
	ref := domain.TaskGroupRef{ID: g.ID, Revision: g.Revision}
	must(t, h.Store.SetTaskGroup(h.ctx, "project", h.id.Root, 0, ref))
	limit := int64(1)
	must(t, h.Store.SetTaskGroupLimit(h.ctx, "project", ref, &limit))
	_, err = h.Store.SetTaskCostLimit(h.ctx, h.id.Root, &limit)
	must(t, err)
	must(t, h.perform(h.ctx, c, a))
	return h, a, c, calls
}

func TestReaderMalformedTokensChargeLimits(t *testing.T) {
	h, a, _, calls := readerWithSpendLimits(t, `{"usage":{"cost_usd":1,"prompt_tokens":9.0,"completion_tokens":2},"choices":[{"message":{"content":"bad"},"finish_reason":"stop"}]}`)
	ok, dispatchErr := h.DispatchOne(h.ctx, h.id, a)
	budget, err := h.Store.TaskCostLimit(h.ctx, h.id.Root)
	must(t, err)
	if ok || !errors.Is(dispatchErr, domain.ErrTaskCostLimitReached) || !budget.Reached || !budget.GroupReached || budget.ReportedCostUSD != 1 || calls.Load() != 1 {
		t.Fatalf("correction escaped limits: sent=%v err=%v calls=%d budget=%+v", ok, dispatchErr, calls.Load(), budget)
	}
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	usage := view.Steps[0].Usage
	if usage == nil || usage.USD == nil || *usage.USD != 1 || usage.Input != nil || usage.Output == nil || *usage.Output != 2 {
		t.Fatal(usage)
	}
}

func TestReaderMalformedChoiceChargesLimits(t *testing.T) {
	h, a, c, calls := readerWithSpendLimits(t, `{"usage":{"cost_usd":1,"completion_tokens":7},"choices":[{"message":{"content":[]},"finish_reason":"stop"}]}`)
	for range 2 {
		must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	}
	budget, err := h.Store.TaskCostLimit(h.ctx, h.id.Root)
	must(t, err)
	if !budget.Reached || !budget.GroupReached || budget.ReportedCostUSD != 1 || calls.Load() != 1 || h.view().Commands[0].Status != "inspection" {
		t.Fatal(budget, calls.Load())
	}
}

func TestReaderHoldDuringPreflight(t *testing.T) {
	var calls atomic.Int32
	testReaders(t, func(string, assignment) string { calls.Add(1); return `{"content":"accepted"}` })
	h, a, c := claimedReader(t)
	authorize := a.Authorize
	checks := 0
	a.Authorize = func(ctx context.Context, claim Claim) error {
		checks++
		if checks == 2 {
			limit := int64(0)
			_, err := h.Store.SetTaskCostLimit(ctx, h.id.Root, &limit)
			must(t, err)
		}
		return authorize(ctx, claim)
	}
	must(t, h.perform(h.ctx, c, a))
	if calls.Load() != 0 || h.view().Commands[0].Status != "pending" {
		t.Fatal("unsent command stranded", h.view().Commands[0].Status)
	}
	if ok, err := h.DispatchOne(h.ctx, h.id, a); ok || !errors.Is(err, domain.ErrTaskCostLimitReached) || calls.Load() != 0 {
		t.Fatal("unsent command bypassed hold", ok, err, calls.Load())
	}
	budget, err := h.Store.ShutdownBudget(h.ctx, h.id.Root)
	must(t, err)
	must(t, h.Store.ConfirmTaskCostStop(h.ctx, budget))
	_, err = h.Store.SetTaskCostLimit(h.ctx, h.id.Root, nil)
	must(t, err)
	ok, err := h.DispatchOne(h.ctx, h.id, a)
	must(t, err)
	if !ok || calls.Load() != 1 || h.view().State.Replies[c.Effect.Key].Failure != "" || h.view().Commands[0].Status != "gate" {
		t.Fatal("did not resume original attempt")
	}
}

func TestReaderRestartAfterPreStartFailure(t *testing.T) {
	testReaders(t, func(string, assignment) string { t.Error("unexpected dispatch"); return "" })
	h, a, c := claimedReader(t)
	must(t, a.reserveReader(h.ctx, c, ""))
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	out := a.readClaude(h.ctx, c.Effect, "", &claudecode.Fresh{}, "fixed", nil)
	if out.Unknown || out.NotAccepted || !strings.Contains(out.Failure, claudecode.ErrFreshNotStarted.Error()) {
		t.Fatal(out)
	}
	h.restart()
	a.Coordinator = h.Coordinator
	h.now = h.now.Add(lease + time.Second)
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	if v := h.view(); len(v.Commands) != 0 || v.State.Replies[c.Effect.Key].Failure != out.Failure {
		t.Fatal("pre-start rejection lost", v.Commands, v.State.Replies)
	}
}

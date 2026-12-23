package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/cdc"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type harness struct {
	*testing.T
	ctx context.Context
	dir string
	now time.Time
	*Coordinator
	id     Run
	launch Launch
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func (h *harness) restart() {
	h.Helper()
	// Clone the migrated template only for a new fixture. Restarts must
	// reopen the same database through the production recovery path.
	open := sqlitetest.Open
	if h.Coordinator != nil {
		must(h.T, h.Store.Close())
		open = sqlite.Open
	}
	db, err := open(h.dir)
	must(h.T, err)
	h.Coordinator = &Coordinator{Store: db, Clock: func() time.Time { return h.now }, Human: func(context.Context, Run) (string, error) { return "operator", nil }}
}

const implementation = "ao.implementation@1"
const design = "team.design-first@1"

func fixture(t *testing.T, root string, queued bool) *harness {
	t.Helper()
	h := &harness{T: t, ctx: t.Context(), dir: t.TempDir(), now: time.Now().UTC()}
	h.restart()
	t.Cleanup(func() { must(t, h.Store.Close()) })
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Path: h.dir, RegisteredAt: h.now}))
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id = Run{rec.ID, "run"}
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, rec.ID)
	must(t, err)
	src := map[string]string{implementation: flow.Implementation}
	for name, file := range map[string]string{design: "design", "team.specification@1": "specification", "team.review-panel@1": "panel"} {
		data, err := os.ReadFile("../../workflow/testdata/" + file + ".yaml")
		must(t, err)
		src[name] = string(data)
	}
	reg := flow.SimulationRegistry()
	l := Launch{Run: h.id, Epoch: task.Epoch, Policy: 1, Timeout: time.Minute, Inputs: flow.Record{"prompt": "test", "files": []any{}}, Context: flow.Record{"assign": root == design, "source": ref("Snapshot", "checkout")}}
	if queued {
		reg.RequiredSignal = "ready"
		reg.RequiredType = "ReadyProof"
		must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
		q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
		must(t, err)
		_, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
		must(t, err)
		q, _, err = h.Store.GetWorkQueue(h.ctx, "project")
		must(t, err)
		_, err = h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{ProjectID: "project", ID: "item", LaneID: "lane", CreationHash: "hash", Prompt: "test", CreatedAt: h.now, Settings: domain.WorkQueueSettings{Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}})
		must(t, err)
		item, ok, err := h.Store.ClaimWorkQueueItem(h.ctx, "project", "attempt", "dispatch", h.now)
		must(t, err)
		if !ok {
			t.Fatal("not claimed")
		}
		item.LeadSessionID = rec.ID
		item.Phase = "running"
		item.UpdatedAt = h.now
		must(t, h.Store.UpdateWorkQueueItem(h.ctx, item))
		item, _, err = h.Store.GetWorkQueueItem(h.ctx, "item")
		must(t, err)
		l.Generation = q.Generation
		l.Item = item.ID
		l.ItemRevision = item.Revision
		l.Cycle = item.PRCycle
	}
	l.Plan, err = flow.Compile(root, src, reg)
	must(t, err)
	h.launch = l
	return h
}
func ref(kind, id string) flow.Ref { return flow.Ref{Kind: kind, ID: id} }
func (h *harness) start()          { h.Helper(); must(h.T, h.Start(h.ctx, h.launch)) }
func (h *harness) view() View      { h.Helper(); v, err := h.View(h.ctx, h.id); must(h.T, err); return v }
func (h *harness) observe(o Observation) {
	h.Helper()
	must(h.T, h.Observe(h.ctx, h.id, h.view().Version, o))
}
func fact(name, kind string, version int64) Observation {
	key := fmt.Sprint(version)
	subs := []flow.Subject{{Scope: "head", Version: version, Identity: key}}
	return Observation{Source: name + key, Subjects: subs, Facts: []flow.Fact{{Name: "ao." + name, Occurrence: key, Subjects: subs, Value: ref(kind, key), Check: flow.Check{State: flow.Ready}}}}
}
func (h *harness) pin(value string) Pin {
	h.Helper()
	_, _, err := h.Store.AddSessionArtifacts(h.ctx, h.id.Root, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, h.now)
	must(h.T, err)
	rows, err := h.Store.ListSessionArtifacts(h.ctx, h.id.Root)
	must(h.T, err)
	data := []byte(value)
	v, _, err := h.Store.AppendSessionArtifactVersion(h.ctx, domain.SessionArtifactVersion{SessionID: h.id.Root, Path: "plan.md", SHA256: hash(data), Size: int64(len(data)), ModTime: h.now, CreatedAt: h.now, ContentType: "text/plain"}, 50)
	must(h.T, err)
	return Pin{Artifact: rows[0].ID, Session: h.id.Root, Version: v.Version, Content: data}
}

type fake struct {
	execute func(Claim) Result
	inspect func(Claim) Result
}

func (fake) Admit(Claim) error                           { return nil }
func (f fake) Execute(_ context.Context, c Claim) Result { return f.execute(c) }
func (f fake) Inspect(_ context.Context, c Claim) Result { return f.inspect(c) }
func (h *harness) claim(name string) Claim {
	h.Helper()
	c, ok, err := h.claimOne()
	must(h.T, err)
	if !ok || c.Effect.Name != name {
		h.Fatalf("want %s, got %+v %+v", name, c, h.view().State.Failures)
	}
	return c
}
func (h *harness) claimOne() (Claim, bool, error) { return h.Coordinator.claim(h.ctx, h.id, fake{}) }
func (h *harness) write(c Claim, value string) Pin {
	h.Helper()
	p := h.pin(value)
	r := p.Ref()
	must(h.T, h.finish(h.ctx, c, Result{Value: r, Issued: &r, Pins: []Pin{p}}))
	return p
}
func (h *harness) gate(choice string) Decision {
	h.Helper()
	v := h.view()
	if len(v.Commands) != 1 || v.Commands[0].Status != "gate" {
		h.Fatalf("expected gate: %+v", v.State)
	}
	cmd := v.Commands[0]
	e := v.State.Pending[cmd.Path]
	return Decision{Key: e.Key, Evidence: e.Evidence, Choice: choice, RequestID: e.Key, Revision: cmd.Revision, Notes: "more"}
}
func (h *harness) idle() {
	h.Helper()
	before, err := h.Store.LatestSeq(h.ctx)
	must(h.T, err)
	for range 4 {
		must(h.T, h.Sweep(h.ctx, fake{}))
	}
	after, err := h.Store.LatestSeq(h.ctx)
	must(h.T, err)
	if before != after {
		h.Fatalf("idle sweep wrote %d events", after-before)
	}
}

func TestRecoveryDesign(t *testing.T) {
	h := fixture(t, design, true)
	h.start()
	h.write(h.claim("impact-reader"), "impact")
	h.restart()
	test := h.claim("test-reader")
	must(t, h.finish(h.ctx, test, Result{Failure: "not accepted", NotAccepted: true}))
	retry := h.claim("test-reader")
	if test.Effect.Key == retry.Effect.Key || retry.Effect.Attempt != 2 {
		t.Fatal("missing branch retry")
	}
	h.write(retry, "tests")
	first := h.claim("specification-writer")
	a := h.write(first, "draft A")
	revise := h.gate("revise")
	must(t, h.Decide(h.ctx, h.id, revise))
	second := h.claim("specification-writer")
	if second.Effect.Inputs["previous"].(flow.Ref).ID != a.Ref().ID || second.Effect.Inputs["changes"] != "more" || second.Effect.Attempt != 1 || !strings.Contains(second.Effect.Path, "/round/2/") {
		t.Fatal(second)
	}
	b := h.write(second, "draft B")
	h.restart()
	h.idle()
	approve := h.gate("approve")
	stale := approve
	stale.Evidence = revise.Evidence
	if !errors.Is(h.Decide(h.ctx, h.id, stale), ErrStale) {
		t.Fatal("accepted stale evidence")
	}
	if err := h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, ""); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatal("gate did not fence closure", err)
	}
	for i := range 55 {
		h.pin(fmt.Sprint(i))
	}
	_, err := h.Store.ApplySessionArtifactChanges(h.ctx, h.id.Root, domain.SessionArtifactChanges{Move: []domain.SessionArtifactMove{{ID: b.Artifact, From: "plan.md", To: "other.md"}}})
	must(t, err)
	must(t, h.Store.DeleteSessionArtifactVersions(h.ctx, h.id.Root))
	must(t, h.Decide(h.ctx, h.id, approve))
	h.restart()
	must(t, h.Decide(h.ctx, h.id, approve))
	stale = approve
	stale.Choice = "reject"
	if !errors.Is(h.Decide(h.ctx, h.id, stale), ErrStale) {
		t.Fatal("accepted conflicting duplicate")
	}
	lead := h.claim("task.lead")
	data, err := h.Artifact(h.ctx, h.id, lead.Effect.Inputs["plan"].(flow.Ref).ID)
	must(t, err)
	if string(data) != "draft B" {
		t.Fatal(string(data))
	}
	must(t, h.finish(h.ctx, lead, Result{Value: ref("Receipt", "assigned")}))
	h.observe(fact("readyForHuman", "ReadyProof", 1))
	h.restart()
	must(t, h.Sweep(h.ctx, nil))
	v := h.view()
	if len(v.Signals) != 1 || !v.Signals[0].Offered || v.State.Outcome != "" {
		t.Fatal(v.Signals)
	}
	var signal flow.Signal
	must(t, decode(v.Signals[0].Evidence, &signal))
	if signal.Occurrence != fact("readyForHuman", "ReadyProof", 1).Facts[0].Key() || !strings.Contains(signal.Path, "/call/") {
		t.Fatal(signal)
	}
	item, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
	must(t, err)
	item.State = "completed"
	item.Outcome = "completed"
	item.Phase = "completed"
	item.CompletedAt = &h.now
	if h.Store.UpdateWorkQueueItem(h.ctx, item) == nil || h.Store.DeliverWorkflowOffer(h.ctx, item, "forged") == nil {
		t.Fatal("false success")
	}
	must(t, h.Store.DeliverWorkflowOffer(h.ctx, item, signal.Key))
	if h.Store.DeliverWorkflowOffer(h.ctx, item, signal.Key) == nil || h.view().Signals[0].Receipt == "" {
		t.Fatal("missing or repeated receipt")
	}
	h.observe(fact("completionCandidate", "CompletionCandidate", 1))
	close := h.claim("ao.requestCompletion")
	must(t, h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, close.Effect.Key))
	must(t, h.finish(h.ctx, close, Result{Value: ref("Receipt", "closed")}))
	h.observe(fact("taskCompleted", "Settlement", 1))
	if h.view().State.Outcome != "success" {
		t.Fatal("parent stuck")
	}
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestRecoveryClaimRace(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("mergeEligible", "MergeTarget", 1))
	var wg sync.WaitGroup
	got := make(chan Claim, 8)
	for range 8 {
		wg.Go(func() {
			c, ok, err := h.claimOne()
			if err != nil {
				t.Error(err)
			}
			if ok {
				got <- c
			}
		})
	}
	wg.Wait()
	if len(got) != 1 {
		t.Fatal(len(got))
	}
	call := <-got
	h.restart()
	h.now = h.now.Add(lease)
	inspections := 0
	must(t, h.Sweep(h.ctx, fake{inspect: func(c Claim) Result {
		inspections++
		if c.Effect.Key != call.Effect.Key || c.Generation != 2 {
			t.Fatal(c)
		}
		return Result{Unknown: true}
	}}))
	if inspections != 1 || h.view().Commands[0].Status != "inspection" {
		t.Fatal("unknown not retained")
	}
	if !errors.Is(h.finish(h.ctx, call, Result{Value: ref("Receipt", "late")}), ErrStale) {
		t.Fatal("accepted expired generation")
	}
	h.idle()
	must(t, h.Reconcile(h.ctx, h.id, call.Effect.Key, fake{inspect: func(c Claim) Result {
		return Result{Value: ref("Receipt", "confirmed")}
	}}))
	if len(h.view().Commands) != 0 {
		t.Fatal("inspection did not settle")
	}
}

func TestRecoveryReviewPanel(t *testing.T) {
	h := fixture(t, implementation, false)
	plan := panelPlan(t, flow.SimulationRegistry())
	spec := h.pin("spec")
	h.launch.Plan = plan
	h.launch.Inputs["plan"] = spec.Ref()
	h.launch.Pins = []Pin{spec}
	h.start()
	h.observe(fact("reviewTarget", "ReviewTarget", 1))
	reserve := h.claim("ao.reserveReview")
	diff := h.pin("diff")
	pass := flow.Ref{Kind: "ReviewPass", ID: "pass", Fields: flow.Record{"head": ref("Head", "A"), "diff": diff.Ref(), "source": ref("Snapshot", "A")}}
	must(t, h.finish(h.ctx, reserve, Result{Value: pass, Pins: []Pin{diff}}))
	var calls []Claim
	for _, role := range []string{"general", "context", "spec", "security"} {
		calls = append(calls, h.claim(role+"-reviewer"))
	}
	for i, index := range []int{3, 1, 0, 2} {
		call := calls[index]
		report := flow.Record{"approved": true, "requiredChanges": []any{}, "suggestions": []any{}, "summary": call.Effect.Name}
		if i == 2 {
			h.restart()
		}
		must(t, h.finish(h.ctx, call, Result{Value: report}))
		if i < 3 {
			if _, ok, err := h.claimOne(); ok || err != nil {
				t.Fatal("partial publication", err)
			}
		}
	}
	publish := h.claim("ao.submitReview")
	reports := publish.Effect.Inputs["report"].(flow.Record)["reports"].([]any)
	for i, report := range reports {
		if report.(flow.Record)["summary"] != calls[i].Effect.Name {
			t.Fatal("arrival order leaked")
		}
	}
	h.restart()
	h.now = h.now.Add(lease)
	must(t, h.Sweep(h.ctx, fake{inspect: func(c Claim) Result {
		if c.Effect.Key != publish.Effect.Key {
			t.Fatal("wrong publication")
		}
		return Result{Value: ref("Receipt", "published")}
	}}))
	h.idle()
	_, err := h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestRecoveryFences(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	if err := h.Start(h.ctx, h.launch); !errors.Is(err, ErrStale) {
		t.Fatal("duplicate owner", err)
	}
	before := h.view().Version
	a := fact("ciFailure", "CIFailure", 1)
	h.observe(a)
	must(t, h.Observe(h.ctx, h.id, before, a))
	if err := h.Observe(h.ctx, h.id, before, Observation{Source: "stale"}); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	h.observe(Observation{Source: "hold", Hold: "locked"})
	if _, ok, err := h.claimOne(); ok || err != nil {
		t.Fatal("held claim", err)
	}
	h.observe(Observation{Source: "resume", NextPolicy: 2})
	v := h.view().Version
	v.Policy--
	if err := h.Observe(h.ctx, h.id, v, Observation{Source: "old policy"}); !errors.Is(err, ErrStale) {
		t.Fatal(err)
	}
	old := h.claim("ao.sendCI")
	h.observe(fact("ciFailure", "CIFailure", 2))
	if _, ok, err := h.claimOne(); ok || err != nil {
		t.Fatal("concurrent session write", err)
	}
	must(t, h.finish(h.ctx, old, Result{Value: ref("Receipt", "old")}))
	current := h.claim("ao.sendCI")
	if current.Effect.Key == old.Effect.Key || current.Effect.Subjects[0].Version != 2 {
		t.Fatal("stale command advanced")
	}
	h.observe(Observation{Source: "cancel", Stop: "cancelled"})
	if !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, ""), domain.ErrTaskUnsettled) {
		t.Fatal("lost admitted operation")
	}
	must(t, h.finish(h.ctx, current, Result{Value: ref("Receipt", "late")}))
	if h.view().State.Outcome != "stopped" {
		t.Fatal("late advancement")
	}
	h.idle()
	_, err := h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestRecoveryDeadlineAndCost(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("ciFailure", "CIFailure", 1))
	limit := int64(0)
	_, err := h.Store.SetTaskCostLimit(h.ctx, h.id.Root, &limit)
	must(t, err)
	if _, ok, err := h.claimOne(); ok || !errors.Is(err, domain.ErrTaskCostLimitReached) {
		t.Fatal("cost fence", err)
	}
	h.restart()
	h.now = h.now.Add(time.Minute)
	must(t, h.Sweep(h.ctx, fake{}))
	if len(h.view().State.Failures) != 1 {
		t.Fatal("deadline lost")
	}
	h.idle()
}
func TestRecoveryExitDrainsAdmittedWork(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("reviewBatch", "ReviewBatch", 1))
	review := h.claim("ao.requestNativeReview")
	h.observe(fact("taskCompleted", "Settlement", 1))
	h.restart()
	h.observe(fact("ciFailure", "CIFailure", 1))
	if _, ok, err := h.claimOne(); ok || err != nil {
		t.Fatal("late subscription", err)
	}
	must(t, h.finish(h.ctx, review, Result{Value: ref("Receipt", "report")}))
	if h.view().State.Outcome != "success" {
		t.Fatal("watch did not drain")
	}
}
func TestRecoveryLifecycle(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("completionCandidate", "CompletionCandidate", 1))
	candidate := h.claim("ao.requestCompletion")
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	if _, _, err = h.Store.BeginTaskOperation(h.ctx, h.id.Root, "other", domain.TaskComplete, "accepted", task.Revision, h.now); !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatal("unrelated request bypassed", err)
	}
	_, _, err = h.Store.BeginTaskOperation(h.ctx, h.id.Root, candidate.Effect.Key, domain.TaskComplete, "accepted", task.Revision, h.now)
	must(t, err)
	h.observe(fact("ciFailure", "CIFailure", 2))
	if _, ok, err := h.claimOne(); ok || !errors.Is(err, domain.ErrTaskOperationActive) {
		t.Fatal("dispatch after transfer", err)
	}
	if !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, candidate.Effect.Key), domain.ErrTaskUnsettled) {
		t.Fatal("stale transfer")
	}
}

func TestRecoveryOldEpoch(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("ciFailure", "CIFailure", 1))
	claim := h.claim("ao.sendCI")
	v := h.view().Version
	must(t, sqlitetest.ArchiveTask(h.ctx, h.Store, h.id.Root))
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	_, err = taskworkflow.New(h.Store, inert{}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, Command: domain.TaskRestore, RequestID: "restore", ExpectedRevision: task.Revision})
	must(t, err)
	must(t, h.finish(h.ctx, claim, Result{Value: ref("Receipt", "old")}))
	if err = h.Observe(h.ctx, h.id, v, fact("ciFailure", "CIFailure", 2)); !errors.Is(err, ErrStale) {
		t.Fatal("old epoch advanced", err)
	}
	if h.view().Revision != v.Revision {
		t.Fatal("late receipt woke old graph")
	}
	h.id.ID = "second"
	h.launch.Run = h.id
	h.launch.Epoch++
	h.start()
	h.idle()
}

type inert struct{ taskworkflow.Effects }

func (inert) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}

func TestRecoveryStaleOffer(t *testing.T) {
	h := fixture(t, implementation, true)
	h.start()
	h.observe(fact("readyForHuman", "ReadyProof", 1))
	must(t, h.Sweep(h.ctx, nil))
	sig := h.view().Signals[0]
	h.observe(fact("prOpened", "Head", 2))
	must(t, h.Sweep(h.ctx, nil))
	item, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
	must(t, err)
	item.State = "completed"
	item.Outcome = "completed"
	item.Phase = "completed"
	item.CompletedAt = &h.now
	if err = h.Store.DeliverWorkflowOffer(h.ctx, item, sig.SignalKey); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("stale offer admitted", err)
	}
	if h.view().Signals[0].Receipt != "" {
		t.Fatal("false receipt")
	}
}
func TestRecoveryCancellationDuringIO(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("ciFailure", "CIFailure", 1))
	ok, err := h.DispatchOne(h.ctx, h.id, fake{execute: func(c Claim) Result {
		h.observe(Observation{Source: "cancel", Stop: "cancelled"})
		return Result{Value: ref("Receipt", "late")}
	}})
	must(t, err)
	if !ok || h.view().State.Outcome != "stopped" || len(h.view().Commands) > 0 {
		t.Fatal("receipt lost or advanced cancelled run")
	}
}

type stopEffects struct {
	inert
	duringStop *Observation
	h          *harness
}

func (e stopEffects) StopMember(ctx context.Context, _ domain.TaskOperation, member domain.TaskStoppedMember) error {
	_, err := e.h.Store.MutateSessionRecord(ctx, member.SessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityExited
		return true, nil
	})
	if err != nil {
		return err
	}
	// The lifecycle owns dispatch. A new durable observation may still
	// invalidate its original candidate during shutdown.
	if e.duringStop != nil {
		e.h.observe(*e.duringStop)
	}
	return nil
}

// Lose the result between the lifecycle commit and workflow receipt.
type lostCompletionReceipt struct{ *Implementation }

func (a lostCompletionReceipt) Execute(ctx context.Context, c Claim) Result {
	a.Implementation.Execute(ctx, c)
	return Result{Unknown: true}
}

func TestRecoveryStaleCommitReleasesTask(t *testing.T) {
	for _, scenario := range []string{"new work", "same subject blocked", "restart"} {
		t.Run(scenario, func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.start()
			a := bindPanel(h, nil)
			pr := domain.PullRequest{SessionID: h.id.Root, Number: 1, URL: "https://github.com/o/a/pull/1", HeadSHA: "A", Merged: true, Closed: true, UpdatedAt: h.now}
			must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			h.candidates(a, "merged")
			key := h.view().Commands[0].EffectKey
			update := fact("feedbackReady", "FeedbackBatch", 2)
			if scenario != "new work" {
				task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
				must(t, err)
				update = Observation{Source: "revoked"}
				update.add(flow.CompletionEvidence(task, flow.Check{State: flow.Blocked, Reason: "no longer eligible"}))
			}
			calls := 0
			a.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h, duringStop: &update})}
			var receiver Adapter = a
			if scenario == "restart" {
				receiver = lostCompletionReceipt{a}
			}
			ok, err := h.DispatchOne(h.ctx, h.id, receiver)
			must(t, err)
			if !ok || calls != 1 {
				t.Fatal("completion not dispatched")
			}
			op, found, err := h.Store.GetTaskOperationByRequest(h.ctx, key)
			must(t, err)
			if !found || op.Phase != domain.TaskOperationFailed || op.Error != domain.ErrTaskUnsettled.Error() {
				t.Fatal("expected stale closure", op)
			}
			if scenario == "restart" {
				h.restart()
				h.now = h.now.Add(lease + time.Second)
				a = bindPanel(h, nil)
				a.Sessions = completionReceiver{} // resuming a terminal operation is invalid
				ok, err = h.DispatchOne(h.ctx, h.id, a)
				must(t, err)
				if !ok {
					t.Fatal("missing expired claim")
				}
			}
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			if task.Lifecycle != domain.TaskOpen || task.Operation != nil {
				t.Fatal("stale completion left owner", task)
			}
			v := h.view()
			if v.State.Replies[key].Failure != op.Error {
				t.Fatal("missing recorded failure", v.State.Replies[key], len(v.Commands))
			}
			for _, cmd := range v.Commands {
				if cmd.EffectKey == key {
					t.Fatal("failed completion held lifecycle")
				}
			}
			if scenario == "new work" {
				h.claim("ao.sendFeedback")
				return
			}
			h.candidates(a, "fresh")
			if len(h.view().Commands) != 1 || h.view().Commands[0].EffectKey == key {
				t.Fatal("missing fresh completion command")
			}
			a.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			h.dispatch(a)
			h.candidates(a, "completed")
			if calls != 2 || h.view().State.Outcome != "success" {
				t.Fatal("failed closure blocked later completion")
			}
		})
	}
}

func TestRecoveryServe(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("ciFailure", "CIFailure", 1))
	events := cdc.NewBroadcaster()
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	calls := make(chan Claim, 2)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		h.Serve(ctx, events, fake{execute: func(c Claim) Result {
			calls <- c
			return Result{Value: ref("Receipt", c.Effect.Key)}
		}}, func(err error) {
			if ctx.Err() == nil {
				t.Error(err)
			}
		})
	}()
	expect := func(name string) {
		t.Helper()
		select {
		case c := <-calls:
			if c.Effect.Name != name {
				t.Fatal(c)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("missing %s", name)
		}
	}
	expect("ao.sendCI")
	seq, err := h.Store.LatestSeq(ctx)
	must(t, err)
	for {
		err = h.Observe(ctx, h.id, h.view().Version, fact("stackConflict", "Conflict", 1))
		if !errors.Is(err, ErrStale) {
			break
		}
	}
	must(t, err)
	rows, err := h.Store.EventsAfter(ctx, seq, 100)
	must(t, err)
	for _, e := range rows {
		events.Publish(e)
	}
	expect("ao.sendConflict")
	cancel()
	<-finished
	if events.SubscriberCount() != 0 {
		t.Fatal("subscriber leaked")
	}
}

func (h *harness) deliveryItem() domain.WorkQueueItem {
	h.Helper()
	item, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
	must(h.T, err)
	item.State = "completed"
	item.Outcome = "completed"
	item.Phase = "completed"
	item.CompletedAt = &h.now
	return item
}
func (h *harness) deliver(key string) {
	h.Helper()
	item := h.deliveryItem()
	must(h.T, h.Store.DeliverWorkflowOffer(h.ctx, item, key))
	if !errors.Is(h.Store.DeliverWorkflowOffer(h.ctx, item, key), domain.ErrWorkQueueConflict) {
		h.Fatal("duplicate delivery")
	}
}
func TestRecoveryConcurrentDeliveryAndCompletion(t *testing.T) {
	for _, order := range []string{"delivery first", "completion first", "queue restart after completion"} {
		t.Run(order, func(t *testing.T) {
			h := fixture(t, implementation, true)
			h.start()
			o := fact("readyForHuman", "ReadyProof", 1)
			o.Facts = append(o.Facts, fact("completionCandidate", "CompletionCandidate", 1).Facts...)
			h.observe(o)
			h.restart()
			must(t, h.Sweep(h.ctx, nil))
			key := h.view().Signals[0].SignalKey
			if order == "delivery first" {
				h.deliver(key)
			}
			c := h.claim("ao.requestCompletion")
			if order != "delivery first" && !errors.Is(h.Store.DeliverWorkflowOffer(h.ctx, h.deliveryItem(), key), domain.ErrWorkQueueConflict) {
				t.Fatal("delivered during an unresolved claim")
			}
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			_, err = taskworkflow.New(h.Store, stopEffects{h: h}).Run(h.ctx, taskworkflow.Request{
				TaskID: h.id.Root, Command: domain.TaskComplete, Reason: "accepted", RequestID: c.Effect.Key, ExpectedRevision: task.Revision,
			})
			must(t, err)
			must(t, h.finish(h.ctx, c, Result{Value: ref("Receipt", "closed")}))
			h.observe(fact("taskCompleted", "Settlement", 1))
			h.restart()
			if order == "queue restart after completion" {
				q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
				must(t, err)
				q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, false, "ready", h.now)
				must(t, err)
				q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
				must(t, err)
				item := h.deliveryItem()
				if !errors.Is(h.Store.DeliverWorkflowOffer(h.ctx, item, key), domain.ErrWorkQueueConflict) {
					t.Fatal("outdated binding delivered")
				}
				refresh := fact("readyForHuman", "ReadyProof", 1)
				refresh.Source = "confirm after queue restart"
				refresh.RefreshQueue = &QueueBinding{Generation: q.Generation, ItemRevision: item.Revision}
				v := h.view().Version
				forged := fact("readyForHuman", "ReadyProof", 1)
				forged.Facts[0].Value = ref("ReadyProof", "replacement")
				for _, invalid := range []Observation{{}, forged, fact("taskCompleted", "Settlement", 1), fact("readyForHuman", "ReadyProof", 2)} {
					invalid.Source = refresh.Source
					invalid.RefreshQueue = refresh.RefreshQueue
					if err := h.Observe(h.ctx, h.id, v, invalid); err == nil || h.view().Version != v {
						t.Fatal("invalid proof updated completed run", err)
					}
				}
				must(t, h.Observe(h.ctx, h.id, v, refresh))
				h.restart()
				must(t, h.Observe(h.ctx, h.id, v, refresh))
				h.idle()
				if err := h.Observe(h.ctx, h.id, h.view().Version, fact("ciFailure", "CIFailure", 1)); err == nil {
					t.Fatal("reopened handler after completion")
				}
			}
			if order != "delivery first" {
				h.deliver(key)
			}
			v := h.view()
			if v.State.Outcome != "success" || len(v.Signals) != 1 || v.Signals[0].Receipt == "" {
				t.Fatal(v.State.Outcome, v.Signals)
			}
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
}
func TestRecoveryPolicyWithFreshProof(t *testing.T) {
	h := fixture(t, implementation, true)
	h.start()
	h.observe(fact("readyForHuman", "ReadyProof", 1))
	must(t, h.Sweep(h.ctx, nil))
	o := fact("readyForHuman", "ReadyProof", 2)
	o.NextPolicy = 2
	h.observe(o)
	h.restart()
	must(t, h.Sweep(h.ctx, nil))
	v := h.view()
	if len(v.Signals) != 2 || v.Signals[0].Offered || !v.Signals[1].Offered || v.Policy != 2 {
		t.Fatal("wrong offers after policy update")
	}
	h.deliver(v.Signals[1].SignalKey)
}

func TestRecoveryQueueRefresh(t *testing.T) {
	h := fixture(t, implementation, true)
	h.start()
	h.observe(fact("readyForHuman", "ReadyProof", 1))
	must(t, h.Sweep(h.ctx, nil))
	key := h.view().Signals[0].SignalKey
	lifecycle := func(command domain.TaskCommand) {
		task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
		must(t, err)
		_, err = taskworkflow.New(h.Store, stopEffects{h: h}).Run(h.ctx, taskworkflow.Request{TaskID: h.id.Root, Command: command, RequestID: string(command), ExpectedRevision: task.Revision})
		must(t, err)
	}
	lifecycle(domain.TaskHold)
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, false, "ready", h.now)
	must(t, err)
	lifecycle(domain.TaskReleaseHold)
	q, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	h.restart()
	item := h.deliveryItem()
	if q.Generation == h.launch.Generation || item.Revision <= h.launch.ItemRevision+1 {
		t.Fatal("fixture did not change binding")
	}
	if !errors.Is(h.Store.DeliverWorkflowOffer(h.ctx, item, key), domain.ErrWorkQueueConflict) {
		t.Fatal("accepted stale binding")
	}
	before := h.view().Version
	for _, bad := range []QueueBinding{{q.Generation - 1, item.Revision}, {q.Generation, item.Revision - 1}} {
		err = h.Observe(h.ctx, h.id, before, Observation{Source: "refresh", RefreshQueue: &bad})
		if !errors.Is(err, ErrStale) || h.view().Version != before {
			t.Fatal("stale refresh committed", err)
		}
	}
	refresh := Observation{Source: "refresh", RefreshQueue: &QueueBinding{Generation: q.Generation, ItemRevision: item.Revision}}
	must(t, h.Observe(h.ctx, h.id, before, refresh))
	h.restart()
	must(t, h.Observe(h.ctx, h.id, before, refresh))
	if h.view().Signals[0].Offered {
		t.Error("old proof survived refresh")
	}
	if !errors.Is(h.Store.DeliverWorkflowOffer(h.ctx, item, key), domain.ErrWorkQueueConflict) {
		t.Fatal("revived old proof")
	}
	h.observe(fact("ciFailure", "CIFailure", 2))
	c := h.claim("ao.sendCI")
	must(t, h.finish(h.ctx, c, Result{Value: ref("Receipt", "sent")}))
	h.observe(fact("readyForHuman", "ReadyProof", 2))
	must(t, h.Sweep(h.ctx, nil))
	h.deliver(h.view().Signals[1].SignalKey)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestRecoveryOfferAvailability(t *testing.T) {
	h := fixture(t, implementation, true)
	h.start()
	h.observe(fact("readyForHuman", "ReadyProof", 1))
	must(t, h.Sweep(h.ctx, nil))
	key := h.view().Signals[0].SignalKey
	unavailable := fact("readyForHuman", "ReadyProof", 1)
	unavailable.Source = "outage"
	unavailable.Facts[0].Check = flow.Check{State: flow.Unknown, Reason: "provider unavailable"}
	unavailable.Facts[0].Value = nil
	h.observe(unavailable)
	if !errors.Is(h.Store.DeliverWorkflowOffer(h.ctx, h.deliveryItem(), key), domain.ErrWorkQueueConflict) {
		t.Fatal("delivered during outage")
	}
	h.restart()
	h.observe(Observation{Source: "policy", NextPolicy: 2})
	if h.view().Signals[0].Offered {
		t.Fatal("policy change revived stale proof")
	}
	fresh := fact("readyForHuman", "ReadyProof", 1)
	fresh.Source = "recovered"
	h.observe(fresh)
	h.deliver(key)
	recovered := h.view().Signals[0].Receipt
	fresh.Source = "again"
	h.observe(fresh)
	v := h.view()
	if recovered == "" || len(v.Signals) != 1 || v.Signals[0].Receipt != recovered || v.Signals[0].Offered {
		t.Fatal("reopened consumed proof")
	}
	_, err := h.Replay(h.ctx, h.id)
	must(t, err)
}

func TestRecoveryInspectBeforeLifecycleResume(t *testing.T) {
	for _, status := range []string{"checking", "inspection"} {
		t.Run(status, func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.start()
			h.observe(fact("completionCandidate", "CompletionCandidate", 1))
			claim := h.claim("ao.requestCompletion")
			task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
			must(t, err)
			op, _, err := h.Store.BeginTaskOperation(h.ctx, h.id.Root, claim.Effect.Key, domain.TaskComplete, "accepted", task.Revision, h.now)
			must(t, err)
			h.restart()
			h.now = h.now.Add(lease)
			resume := func() {
				if !errors.Is(h.Store.CheckWorkflowClosure(h.ctx, h.id.Root, "another"), domain.ErrTaskUnsettled) {
					t.Fatal("other request exempted")
				}
				task, err := taskworkflow.New(h.Store, stopEffects{h: h}).Resume(h.ctx, op.ID)
				must(t, err)
				if task.Lifecycle != domain.TaskCompleted {
					t.Fatal(task.Lifecycle)
				}
			}
			must(t, h.Sweep(h.ctx, fake{inspect: func(c Claim) Result {
				if c.Effect.Key != claim.Effect.Key {
					t.Fatal("wrong inspection")
				}
				if status == "checking" {
					resume()
				}
				return Result{Unknown: true}
			}}))
			if h.view().Commands[0].Status != "inspection" {
				t.Fatal("unresolved command lost")
			}
			if status == "inspection" {
				resume()
			}
			must(t, h.Reconcile(h.ctx, h.id, claim.Effect.Key, fake{inspect: func(Claim) Result { return Result{Value: ref("Receipt", "confirmed")} }}))
			h.observe(fact("taskCompleted", "Settlement", 1))
			if h.view().State.Outcome != "success" {
				t.Fatal("workflow did not settle")
			}
		})
	}
}

func TestRecoveryInspectionCannotAdmitCompletion(t *testing.T) {
	h := fixture(t, implementation, false)
	h.start()
	h.observe(fact("completionCandidate", "CompletionCandidate", 1))
	claim := h.claim("ao.requestCompletion")
	h.now = h.now.Add(lease)
	must(t, h.Sweep(h.ctx, fake{inspect: func(Claim) Result { return Result{Unknown: true} }}))
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	_, _, err = h.Store.BeginTaskOperation(h.ctx, h.id.Root, claim.Effect.Key, domain.TaskComplete, "accepted", task.Revision, h.now)
	if !errors.Is(err, domain.ErrTaskUnsettled) {
		t.Fatal("inspection admitted a new completion", err)
	}
}

func panelPlan(t *testing.T, reg flow.Registry) flow.Plan {
	t.Helper()
	plan, err := flow.Compile("team.implementation@1", panelSources(t), reg)
	must(t, err)
	return plan
}

func panelSources(t *testing.T) map[string]string {
	t.Helper()
	const custom = "team.implementation@1"
	read := func(file string) string {
		data, err := os.ReadFile("../../workflow/testdata/" + file + ".yaml")
		must(t, err)
		return string(data)
	}
	prefix, _, _ := strings.Cut(flow.Implementation, "  - id: review")
	_, suffix, _ := strings.Cut(flow.Implementation, "  - id: ci")
	handler := strings.ReplaceAll(strings.TrimSpace(read("replacement")), "\n", "\n    ")
	source := strings.NewReplacer(implementation, custom, "Artifact?", "Artifact").Replace(prefix) + "  - " + handler + "\n  - id: ci" + suffix
	return map[string]string{custom: source, "team.review-panel@1": read("panel")}
}

func TestOpenedReaderRestart(t *testing.T) {
	const name = "team.watched@1"
	const src = `apiVersion: ao/v1
id: team.watched@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {result: Settlement}
watch:
  - id: observe
    event: ao.prOpened
    steps:
      - {id: design, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}
steps:
  - {id: done, wait: ao.taskCompleted}
  - end: {result: $done}
`
	spec, err := os.ReadFile("../../workflow/testdata/specification.yaml")
	must(t, err)
	registry := flow.SimulationRegistry()
	writer := registry.Roles["specification-writer"]
	writer.Profile = "fixture"
	registry.Roles["specification-writer"] = writer
	p, err := flow.Compile(name, map[string]string{name: src, "team.specification@1": string(spec)}, registry)
	must(t, err)
	for _, tc := range []string{"closed", "revised", "unsent", "before-reservation", "reserved"} {
		t.Run(tc, func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.launch.Plan = p
			h.start()
			cycle := flow.Revision(nil, "cycle", "run")
			open := func(sha string) {
				head := flow.HeadSubject(h.view().State.Subjects, "url", sha)
				h.observe(Observation{Source: sha, Subjects: []flow.Subject{cycle, head}, Facts: []flow.Fact{flow.Opened(cycle, "url", sha)}})
			}
			revise := func(notes string) {
				d := h.gate("revise")
				d.Notes = notes
				must(t, h.Decide(h.ctx, h.id, d))
			}
			open("A")
			h.write(h.claim("specification-writer"), "draft")
			revise("X")
			if tc == "unsent" || tc == "before-reservation" {
				var claim Claim
				if tc == "before-reservation" {
					claim = h.claim("specification-writer")
				}
				h.observe(Observation{Source: "close", Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, "url", "closed/A")}})
				h.restart()
				if tc == "before-reservation" {
					adapter := Implementation{Coordinator: h.Coordinator, Run: h.id, Plan: p}
					err := adapter.reserveCheckedReader(h.ctx, claim, "")
					if !errors.Is(err, errReaderPreflight) {
						t.Fatal("stale claim passed reservation", err)
					}
					must(t, h.finish(h.ctx, claim, readerReservationFailure(err)))
				}
				if _, ok, err := h.claimOne(); err != nil || ok {
					t.Fatal("started a reader after closure", err)
				}
				if v := h.view(); len(v.Commands) != 0 || len(v.State.Pending) != 0 || v.State.Outcome != "" {
					t.Fatal("unsent reader was not retired", len(v.Commands), v.State.Outcome)
				}
				open("B")
				revise("X")
				h.write(h.claim("specification-writer"), "draft X")
				h.gate("approve")
				_, err := h.Replay(h.ctx, h.id)
				must(t, err)
				return
			}
			x := h.claim("specification-writer")
			if tc == "reserved" {
				adapter := Implementation{Coordinator: h.Coordinator, Run: h.id, Plan: p}
				must(t, adapter.reserveCheckedReader(h.ctx, x, ""))
				h.observe(Observation{Source: "close", Subjects: []flow.Subject{flow.HeadSubject(h.view().State.Subjects, "url", "closed/A")}})
				err := adapter.reserveCheckedReader(h.ctx, x, "")
				if err == nil || !readerReservationFailure(err).Unknown {
					t.Fatal("reserved exchange was treated as unsent", err)
				}
				cost := 0.25
				out := adapter.acceptReader(h.ctx, x.Effect, "", readerReply{Payload: `{"content":"draft X"}`}, readerUsage{USD: &cost})
				if out.Unknown || out.Failure != "" {
					t.Fatal(out)
				}
				h.restart()
				adapter.Coordinator = h.Coordinator
				h.now = h.now.Add(lease + time.Second)
				must(t, h.Reconcile(h.ctx, h.id, x.Effect.Key, &adapter))
				v := h.view()
				if len(v.Commands) != 0 || len(v.State.Pending) != 0 || v.State.Replies[x.Effect.Key].Key != x.Effect.Key {
					t.Fatal("reserved reader failed to reconcile")
				}
				if err := h.Reconcile(h.ctx, h.id, x.Effect.Key, &adapter); !errors.Is(err, ErrStale) {
					t.Fatal("repeated lookup accepted", err)
				}
				budget, err := h.Store.TaskCostLimit(h.ctx, h.id.Root)
				must(t, err)
				if budget.ReportedCostUSD != cost {
					t.Fatal("unexpected charge", budget)
				}
			} else if tc == "closed" {
				done := fact("taskCompleted", "Settlement", 1)
				done.Subjects = append(done.Subjects, flow.HeadSubject(h.view().State.Subjects, "url", "closed/A"))
				h.observe(done)
				h.restart()
				h.write(x, "draft X")
				v := h.view()
				if v.State.Outcome != "success" || len(v.Commands) != 0 || len(v.State.Pending) != 0 {
					t.Fatal("watch failed to drain", v.State.Outcome, len(v.Commands))
				}
			} else {
				original := h.write(x, "draft X")
				h.restart()
				open("B")
				revise("Y")
				y := h.claim("specification-writer")
				if y.Effect.Key == x.Effect.Key || y.Effect.Inputs["changes"] != "Y" {
					t.Fatal(y.Effect)
				}
				h.write(y, "draft Y")
				h.restart()
				open("C")
				revise("X")
				gate := h.gate("approve")
				v := h.view()
				if v.State.Pending[v.Commands[0].Path].Inputs["candidate"].(flow.Ref).ID != original.Ref().ID {
					t.Fatal("did not reuse the matching X receipt")
				}
				must(t, h.Decide(h.ctx, h.id, gate))
			}
			h.restart()
			_, err := h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
}

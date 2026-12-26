package workflow

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestWorkflowRecheckLostReply(t *testing.T) {
	testReaders(t, func(string, assignment) string { t.Error("uncertain reader was replayed"); return "" })
	h, a, c := claimedReader(t)
	h.Agents.(*controlledAgents).pauseAfterDelivery = true
	if out := a.Execute(h.ctx, c); !out.Unknown {
		t.Fatal(out)
	}
	must(t, h.Store.FinishCoordinationWork(h.ctx, h.view().Commands[0].AgentRequest, "delivery_unknown", "", "lost confirmation", h.now))

	h.now = h.now.Add(lease + time.Second)
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	recordInspection(t, "receipt", view)
	s := view.Steps[0]
	if s.Control != "recheck" || s.Status != "inspection" || s.Request == "" || s.Key == "" || s.Evidence == "" {
		t.Fatal(s)
	}
	in := GateInput{Operation: "recheck", Run: view.Run, Key: s.Key, Revision: s.Revision, Evidence: s.Evidence, RequestID: "first"}
	if _, err = h.InspectRun(caller.WithAgentScope(h.ctx, "agent", "project"), h.id.Root, &in); !errors.Is(err, ErrStale) {
		t.Fatal("agent accepted", err)
	}
	for _, change := range []func(*GateInput){func(d *GateInput) { d.Run = "other" }, func(d *GateInput) { d.Revision++ }, func(d *GateInput) { d.Evidence = "changed" }, func(d *GateInput) { d.Choice = "approve" }} {
		bad := in
		change(&bad)
		if _, err = h.InspectRun(h.ctx, h.id.Root, &bad); !errors.Is(err, ErrStale) {
			t.Fatal("stale request accepted", err)
		}
	}
	_, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	h.restart()
	a.Coordinator = h.Coordinator
	_, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	host := Host{Coordinator: h.Coordinator}
	ok, err := host.inspectReceipt(h.ctx, a, h.view())
	must(t, err)
	if !ok || h.view().Commands[0].Status != "inspection" {
		t.Fatal("no evidence must remain uncertain")
	}
	_, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	if h.view().Commands[0].Status != "inspection" {
		t.Fatal("duplicate lookup queued")
	}
	in.RequestID = "second"
	if _, err = h.InspectRun(h.ctx, h.id.Root, &in); !errors.Is(err, ErrStale) {
		t.Fatal("stale generation accepted")
	}
	view, err = h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	in.Evidence = view.Steps[0].Evidence
}

func TestWorkflowGateHistoryAndVersion(t *testing.T) {
	n := 0
	testReaders(t, func(string, assignment) string {
		n++
		if n == 1 {
			return `{"content":"draft A"}`
		}
		return `{"content":"draft B"}`
	})
	h := fixture(t, implementation, false)
	host := livePlanning(h, "team.specification@1")
	advanceLive(h, host)
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	gate := view.Steps[1]
	in := GateInput{Run: view.Run, Revision: gate.Revision, Key: gate.Key, Evidence: gate.Evidence, Choice: "revise", Notes: "add a failure criterion", RequestID: "revise"}
	_, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	advanceLive(h, host)
	h.restart()
	view, err = h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	second := view.Steps[len(view.Steps)-1]
	if second.Control != "decide" || second.Location.Node != gate.Location.Node || second.EffectKey == gate.EffectKey || second.Location.Round != 2 || second.Previous.Version != gate.Candidate.Version || second.Candidate.Content != "draft B" || view.Steps[1].Decision.Notes != in.Notes {
		t.Fatal(view)
	}
	in.Choice = "approve"
	in.RequestID = "accept"
	if _, err = h.InspectRun(h.ctx, h.id.Root, &in); !errors.Is(err, ErrStale) {
		t.Fatal("superseded gate accepted")
	}
	in.Key = second.Key
	in.Revision = second.Revision
	if _, err = h.InspectRun(h.ctx, h.id.Root, &in); !errors.Is(err, ErrStale) {
		t.Fatal("substituted evidence")
	}
	in.Evidence = second.Evidence
	view, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	state := h.view().State
	must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		for version, want := range map[string]bool{gate.Candidate.Version: false, second.Candidate.Version: true} {
			approved, err := approvedPlan(h.ctx, q, state, ref("Artifact", version))
			if err != nil {
				return err
			}
			if approved != want {
				t.Fatalf("approval for %s = %v", version, approved)
			}
		}
		return nil
	}))
	if view.Outcome == "success" || n != 2 {
		t.Fatal("workflow gate accepted Planning", view)
	}
}

func TestWorkflowRecheckQueuedAssignment(t *testing.T) {
	for _, stage := range []launchInterruption{beforeDispatch, afterAcceptance} {
		fixture := newLiveQueue(t, false, stage)
		h := fixture.h
		h.now = h.now.Add(lease + time.Second)
		cmd := h.view().Commands[0]
		must(t, h.Reconcile(h.ctx, h.id, cmd.EffectKey, fake{inspect: func(Claim) Result { return Result{Unknown: true} }}))
		view, err := h.InspectRun(h.ctx, h.id.Root, nil)
		must(t, err)
		s := view.Steps[0]
		in := GateInput{Operation: "recheck", Run: view.Run, Revision: s.Revision, Key: s.Key, Evidence: s.Evidence, RequestID: "lookup"}
		for range 2 {
			_, err = h.InspectRun(h.ctx, h.id.Root, &in)
			must(t, err)
		}
		for range 5 {
			advanceLive(h, fixture.host)
		}
		if fixture.lead.sends != 1 || len(h.view().Commands) != 0 {
			t.Fatal("assignment count or command state", stage, fixture.lead.sends, len(h.view().Commands))
		}
	}
}

func livePRGate(t *testing.T, signal string) (*harness, *Host, domain.PullRequest) {
	t.Helper()
	src := flow.Implementation
	if signal == "wait" {
		src = strings.Replace(src, "  - id: closed", `  - {id: opened, wait: ao.prOpened}
  - {id: gate, human: Confirm, with: {target: $opened}, choices: [approve]}
  - id: closed`, 1)
	} else {
		src = strings.Replace(src, "      - {emit: "+signal+",", "      - {id: gate, human: Confirm, with: {target: $event}, choices: [approve]}\n      - {emit: "+signal+",", 1)
	}
	return liveGateSource(t, src)
}

func liveGateSource(t *testing.T, src string) (*harness, *Host, domain.PullRequest) {
	t.Helper()
	h := fixture(t, implementation, false)
	const name = "team.pr-gate@1"
	src = strings.Replace(src, implementation, name, 1)
	_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: name, Source: src})
	must(t, err)
	launch, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: name, Harness: "codex"})
	must(t, err)
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{WorkflowRef: name, WorkflowLaunch: launch, ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "test", false))
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
	advanceLive(h, host)
	return h, host, domain.PullRequest{URL: "https://github.com/org/repo/pull/42", Number: 42, SessionID: h.id.Root, HeadSHA: "A", BaseSHA: "base", UpdatedAt: h.now}
}

func gateChoice(h *harness, target string) GateInput {
	h.Helper()
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(h.T, err)
	for _, step := range view.Steps {
		if step.Status == "gate" && step.Target == target {
			return GateInput{Run: view.Run, Revision: step.Revision, Key: step.Key, Evidence: step.Evidence, Choice: "approve", RequestID: "confirm-" + step.Key}
		}
	}
	h.Fatalf("missing gate for %s: %+v", target, view)
	return GateInput{}
}

func TestOpenedGateClosesWithoutEmission(t *testing.T) {
	for _, state := range []string{"closed", "merged"} {
		t.Run(state, func(t *testing.T) {
			h, host, pr := livePRGate(t, "opened")
			write := func() { must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve)) }
			write()
			advanceLive(h, host)
			gateChoice(h, pr.URL+" A")
			var calls int
			host.Sessions = completionReceiver{calls: &calls, engine: taskworkflow.New(h.Store, stopEffects{h: h})}
			pr.Closed, pr.Merged = state == "closed", state == "merged"
			write()
			advanceLive(h, host)
			if pr.Closed {
				runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
			} else if calls != 1 {
				t.Fatal("expected one automatic completion", calls)
			}
			advanceLive(h, host)
			v := h.view()
			if v.State.Outcome != "success" || len(v.Signals) != 0 || len(v.Commands) != 0 {
				t.Fatalf("outcome %q, signals %d, commands %d", v.State.Outcome, len(v.Signals), len(v.Commands))
			}
		})
	}
}

func TestWorkflowGateHeadChangesBeforeHostWake(t *testing.T) {
	h, host, pr := livePRGate(t, "opened")
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	advanceLive(h, host)
	first := gateChoice(h, pr.URL+" A")
	pr.HeadSHA = "B"
	must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	stale := inspectStable(h).Steps[0]
	if !stale.Superseded || stale.Control != "" || stale.Key != "" || stale.Status != "stale" {
		t.Fatal(stale)
	}
	if _, err := h.InspectRun(h.ctx, h.id.Root, &first); !errors.Is(err, ErrStale) {
		t.Fatal("accepted old head before host wake", err)
	}
	advanceLive(h, host)
	next := gateChoice(h, pr.URL+" B")
	if next.Key == first.Key {
		t.Fatal("reused old gate")
	}
	if _, err := h.InspectRun(h.ctx, h.id.Root, &first); !errors.Is(err, ErrStale) {
		t.Fatal("accepted superseded gate", err)
	}
	h.restart()
	view, err := h.InspectRun(h.ctx, h.id.Root, &next)
	must(t, err)
	_, err = h.Replay(h.ctx, h.id)
	must(t, err)
	if view.Steps[0].Target != pr.URL+" A" || view.Steps[0].Status != "superseded" {
		t.Fatal("lost original target", view.Steps)
	}
}

func TestWorkflowGateTerminalDelivery(t *testing.T) {
	h, _, pr := livePRGate(t, "merged")
	pr.Closed = true
	write := func() {
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
	}
	write()
	o := Observation{Source: "delivery"}
	o.add(flow.DeliveryEvidence(h.view().State.Subjects, flow.Delivery{
		Policy:     flow.DeliveryPolicy{Owner: flow.Queue, AutoMerge: true, ItemID: "item", Revision: 1},
		Targets:    []flow.Target{{URL: pr.URL, HeadSHA: pr.HeadSHA, Terminal: true}},
		Assignment: flow.Check{State: flow.Ready},
	})...)
	h.observe(o)
	in := gateChoice(h, pr.URL+" closed/A")
	for _, changed := range []struct {
		closed bool
		head   string
	}{{false, "A"}, {true, "B"}} {
		pr.Closed, pr.HeadSHA = changed.closed, changed.head
		write()
		if _, err := h.InspectRun(h.ctx, h.id.Root, &in); !errors.Is(err, ErrStale) {
			t.Fatal("accepted changed delivery", changed, err)
		}
	}
	pr.Closed, pr.Merged, pr.HeadSHA = false, true, "A"
	write()
	_, err := h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
}

func TestWorkflowGateBaseChangesBeforeHostWake(t *testing.T) {
	for _, kind := range []string{"opened", "wait"} {
		t.Run(kind, func(t *testing.T) {
			h, host, pr := livePRGate(t, kind)
			write := func() { must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve)) }
			write()
			advanceLive(h, host)
			first := gateChoice(h, pr.URL+" A")
			pr.BaseSHA = "different"
			write()
			if _, err := h.InspectRun(h.ctx, h.id.Root, &first); !errors.Is(err, ErrStale) {
				t.Fatal("accepted old base before host wake", err)
			}
			advanceLive(h, host)
			next := gateChoice(h, pr.URL+" A")
			if next.Key == first.Key || next.Evidence == first.Evidence {
				t.Fatal("reused old gate")
			}
			if _, err := h.InspectRun(h.ctx, h.id.Root, &first); !errors.Is(err, ErrStale) {
				t.Fatal("accepted old base after host wake", err)
			}
			_, err := h.InspectRun(h.ctx, h.id.Root, &next)
			must(t, err)
			pr.BaseSHA = "third"
			write()
			advanceLive(h, host)
			if len(h.view().Signals) != 1 {
				t.Fatal("opened signal repeated or missing")
			}
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
}

func TestAndroidHeldDecision(t *testing.T) {
	h, _ := openingFixture(t, false, true)
	view := inspectStable(h)
	gate := view.Steps[0]
	if gate.Control != "decide" {
		t.Fatal("expected a current operator decision")
	}
	in := GateInput{Run: view.Run, Revision: gate.Revision, Key: gate.Key, Evidence: gate.Evidence, Choice: "approve", RequestID: "phone"}
	runLiveTaskCommand(t, h, domain.TaskHold, "")
	if _, err := h.InspectRun(h.ctx, h.id.Root, &in); err == nil {
		t.Fatal("held decision accepted")
	}
	if step := inspectStable(h).Steps[0]; step.Control != "" || step.Decision != nil {
		t.Fatal("held gate advanced")
	}
}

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
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestWorkflowRecheckLostReply(t *testing.T) {
	testReaders(t, func(string, assignment) string { t.Error("uncertain reader was replayed"); return "" })
	h, a, c := claimedReader(t)
	must(t, a.reserveReader(h.ctx, c, ""))
	h.now = h.now.Add(lease + time.Second)
	must(t, h.Reconcile(h.ctx, h.id, c.Effect.Key, a))
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	s := view.Steps[0]
	if s.Status != "inspection" || s.Request == "" || s.Key == "" || s.Evidence == "" {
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
	cost := 0.25
	if r := a.acceptReader(h.ctx, c.Effect, "", readerReply{Payload: `{"content":"original"}`}, readerUsage{USD: &cost}); r.Unknown {
		t.Fatal(r)
	}
	_, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	_, err = host.inspectReceipt(h.ctx, a, h.view())
	must(t, err)
	view, err = h.InspectRun(h.ctx, h.id.Root, &in)
	must(t, err)
	if len(view.Steps) != 2 || view.Steps[1].Status != "gate" || view.Steps[1].Candidate.Content != "original" || *view.Steps[0].Usage.USD != cost {
		t.Fatal(view)
	}
	budget, err := h.Store.TaskCostLimit(h.ctx, h.id.Root)
	must(t, err)
	if budget.ReportedCostUSD != cost {
		t.Fatal("unexpected charge", budget)
	}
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
	if second.Location.Round != 2 || second.Previous.Version != gate.Candidate.Version || second.Candidate.Content != "draft B" || view.Steps[1].Decision.Notes != in.Notes {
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

func TestWorkflowQueueProfileDriftBeforeClaim(t *testing.T) {
	h := fixture(t, implementation, false)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", "8765")
	d := flow.ExampleDefinitions()[0]
	_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", d)
	must(t, err)
	must(t, h.Store.EnsureWorkQueue(h.ctx, "project", "lane", h.now))
	q, _, err := h.Store.GetWorkQueue(h.ctx, "project")
	must(t, err)
	_, err = h.Store.SetWorkQueueRunning(h.ctx, "project", q.Revision, true, "ready", h.now)
	must(t, err)
	_, err = h.Store.CreateWorkQueueItem(h.ctx, domain.WorkQueueItem{ProjectID: "project", ID: "item", LaneID: "lane", CreationHash: "hash", Prompt: "plan", CreatedAt: h.now, Settings: domain.WorkQueueSettings{TaskType: domain.TaskPlanning, WorkflowRef: d.Ref, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}})
	must(t, err)
	t.Setenv("AO_WORKFLOW_DEEPSEEK_HARNESS_PORT", "8766")
	_, ok, err := h.Store.ClaimWorkQueueItem(h.ctx, "project", "attempt", "dispatch", h.now)
	must(t, err)
	saved, _, err := h.Store.GetWorkQueueItem(h.ctx, "item")
	must(t, err)
	if ok || saved.State != "pending" || saved.Attempt != "" || !strings.Contains(saved.Error, "profile changed") {
		t.Fatal(saved)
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

func TestWorkflowGateHeadChangesBeforeHostWake(t *testing.T) {
	h := fixture(t, implementation, false)
	pr := domain.PullRequest{URL: "https://github.com/org/repo/pull/42", Number: 42, SessionID: h.id.Root, HeadSHA: "A", UpdatedAt: h.now}
	gate := flow.Effect{Subjects: []flow.Subject{flow.HeadSubject(nil, pr.URL, pr.HeadSHA)}}
	for _, head := range []string{"A", "B"} {
		pr.HeadSHA = head
		must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
		err := h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error { return checkGateHeads(h.ctx, q, h.id, gate) })
		if head == "A" {
			must(t, err)
		} else if !errors.Is(err, ErrStale) {
			t.Fatal("head changed", err)
		}
	}
}

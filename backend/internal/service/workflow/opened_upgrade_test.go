package workflow

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Append an original, unversioned input through the same checkpoint and
// journal writer as the old daemon. No current host observation intervenes.
func legacyOpenedStep(h *harness, input flow.RecordedInput) {
	h.Helper()
	must(h.T, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
		r, err := current(h.ctx, q, h.id)
		if err != nil {
			return err
		}
		s, err := checkpoint(r)
		if err != nil {
			return err
		}
		p, err := plan(h.ctx, q, r.Snapshot)
		if err != nil {
			return err
		}
		input.Sequence, input.Now = s.Sequence+1, s.Now
		if r.Continuation {
			input.Sequence = s.Sequence
		}
		return reduce(h.ctx, q, r, s, p, input, fmt.Sprintf("legacy/%d", r.Revision), r.Policy)
	}))
}

func TestLegacyOpenedReplay(t *testing.T) {
	for _, mode := range []string{"watch", "wait"} {
		t.Run(mode, func(t *testing.T) {
			h := fixture(t, implementation, false)
			src := strings.Replace(flow.Implementation, implementation, "team.legacy@1", 1)
			if mode == "watch" {
				src = strings.Replace(src, "      - {emit: opened, value: $event}", "      - {id: gate, human: Confirm, with: {target: $event}, choices: [approve]}", 1)
				src = strings.Replace(src, "opened: Head, ", "", 1)
			} else {
				src = strings.Replace(src, "  - id: closed", `  - {id: opened, wait: ao.prOpened}
  - {id: gate, human: Confirm, with: {target: $opened}, choices: [approve]}
  - id: closed`, 1)
			}
			p, err := flow.Compile("team.legacy@1", map[string]string{"team.legacy@1": src}, flow.SimulationRegistry())
			must(t, err)
			h.launch.Plan = p
			h.start()
			cycle := flow.Revision(nil, "cycle", h.id.ID)
			head := flow.HeadSubject(nil, "url", "A")
			legacyOpenedStep(h, flow.RecordedInput{Subjects: []flow.Subject{cycle, head}, Facts: []flow.Fact{flow.Opened(cycle, "url", "A")}})
			if mode == "wait" {
				legacyOpenedStep(h, flow.RecordedInput{}) // finish the opened signal
			}
			gate := h.gate("approve")
			// Recorded with the reducer at d5d5a52831, before head pinning.
			want := map[string]string{
				"watch": "233c04a695dabb8a1013bcbc3c71ad6808d19b62cb431f1a278e3ff3ba55ce37",
				"wait":  "26ad99aa1e11b9f39e135a649c9a0cb94ef138eb632fead7bedd983601eabad3",
			}
			if gate.Key != want[mode] {
				t.Fatalf("legacy key drifted: %s", gate.Key)
			}
			done := fact("taskCompleted", "Settlement", 1)
			approval := flow.Ref{Kind: "Decision", ID: gate.Key, Fields: flow.Record{
				"choice": "approve", "notes": "", "actor": "operator", "evidence": gate.Evidence,
			}}
			legacyOpenedStep(h, flow.RecordedInput{
				Subjects: done.Subjects, Facts: done.Facts,
				Responses: []flow.Response{{Key: gate.Key, Result: approval}},
			})
			if got := h.view().State.Outcome; got != "success" {
				t.Fatal(got)
			}
			h.restart()
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
}

func TestLiveOpenedGateUpgrade(t *testing.T) {
	for _, mode := range []string{"opened", "wait"} {
		t.Run(mode, func(t *testing.T) {
			h, host, pr := livePRGate(t, mode)
			write := func() { must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve)) }
			write()
			owner, err := h.Store.WorkflowOwner(h.ctx, h.id.Root)
			must(t, err)
			a, err := host.receiver(h.ctx, owner)
			must(t, err)
			v := h.view()
			must(t, host.reactions(h.ctx, a, &v))
			obs, err := a.Candidates(h.ctx, v, "facts")
			must(t, err)
			claims, err := a.Claims(h.ctx, v.State, "facts")
			must(t, err)
			legacyOpenedStep(h, flow.RecordedInput{Subjects: append(obs.Subjects, claims.Subjects...), Facts: append(obs.Facts, claims.Facts...)})
			if row, err := h.Store.WorkflowRun(h.ctx, h.id.ID); err != nil {
				t.Fatal(err)
			} else if row.Continuation {
				legacyOpenedStep(h, flow.RecordedInput{})
			}
			old := h.gate("approve")
			h.restart()
			if mode == "wait" {
				pr.HeadSHA = "B"
				write()
			}
			if err := h.Decide(h.ctx, h.id, old); !errors.Is(err, ErrStale) {
				t.Fatal("accepted old gate", err)
			}
			rec, _, err := h.Store.GetSession(h.ctx, h.id.Root)
			must(t, err)
			host = liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &feedbackSink{}, &nativeLauncher{})
			advanceLive(h, host)
			in := gateChoice(h, pr.URL+" "+pr.HeadSHA)
			if in.Key == old.Key {
				t.Fatal("old key retained")
			}
			rev := h.view().Revision
			advanceLive(h, host)
			if h.view().Revision != rev {
				t.Fatal("idle gate repeatedly refreshed")
			}
			if err := h.Decide(h.ctx, h.id, old); !errors.Is(err, ErrStale) {
				t.Fatal("accepted superseded gate", err)
			}
			_, err = h.InspectRun(h.ctx, h.id.Root, &in)
			must(t, err)
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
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

func TestLegacyOpenedWaitBinding(t *testing.T) {
	for _, mode := range []string{"other-pr", "settled-first"} {
		t.Run(mode, func(t *testing.T) {
			steps := `  - {id: opened, wait: ao.prOpened}
`
			if mode == "other-pr" {
				steps += `  - {id: failure, wait: ao.ciFailure}
`
			} else {
				steps += `  - {id: first, human: First, with: {target: $opened}, choices: [approve, reject]}
  - if: {eq: [$first.choice, reject]}
    then:
      - end: rejected
`
			}
			steps += `  - {id: second, human: Second, with: {target: $opened}, choices: [approve]}
  - id: closed`
			src := strings.Replace(flow.Implementation, "  - id: closed", steps, 1)
			src = strings.Replace(src, "  - id: ci\n    event: ao.ciFailure\n    steps:\n      - action: ao.sendCI\n        with: {failure: $event}\n", "", 1)
			h, _, a := liveGateSource(t, src)
			b := a
			b.URL, b.Number, b.HeadSHA = "https://github.com/org/repo/pull/43", 43, "B"
			write := func(pr domain.PullRequest) {
				must(t, h.Store.WriteSCMObservation(h.ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve))
			}
			write(a)
			cycle := flow.Revision(nil, "cycle", h.id.ID)
			o := Observation{}
			o.add(flow.Opened(cycle, a.URL, a.HeadSHA))
			o.Subjects = append(o.Subjects, flow.HeadSubject(nil, a.URL, a.HeadSHA))
			if mode == "other-pr" {
				write(b)
				o.add(flow.Evidence("ao.ciFailure", flow.Check{State: flow.Ready, PRURL: b.URL, HeadSHA: b.HeadSHA}, "failure", flow.HeadSubject(nil, b.URL, b.HeadSHA)))
			}
			legacyOpenedStep(h, flow.RecordedInput{Subjects: o.Subjects, Facts: o.Facts})
			legacyOpenedStep(h, flow.RecordedInput{}) // complete signal continuation
			var prior Decision
			if mode == "settled-first" {
				prior = h.gate("approve")
				approval := flow.Ref{Kind: "Decision", ID: prior.Key, Fields: flow.Record{"choice": "approve", "actor": "operator", "notes": "", "evidence": prior.Evidence}}
				reply := flow.Response{Key: prior.Key, Result: approval}
				cmd := h.view().Commands[0]
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error { return settle(h.ctx, q, cmd, "settled", "approved-a", reply) }))
				legacyOpenedStep(h, flow.RecordedInput{Responses: []flow.Response{reply}})
				a.Closed = true
				write(b)
			} else {
				a.HeadSHA = "A2"
			}
			old := h.gate("approve")
			write(a)
			h.restart()
			if err := h.Decide(h.ctx, h.id, old); !errors.Is(err, ErrStale) {
				t.Fatal("accepted old gate", err)
			}
			adapter := Implementation{Coordinator: h.Coordinator, Run: h.id}
			fresh, err := adapter.Claims(h.ctx, h.view().State, "refresh")
			must(t, err)
			h.observe(fresh)
			must(t, h.tick(h.ctx, h.id))
			if mode == "other-pr" {
				in := gateChoice(h, a.URL+" A2, "+b.URL+" B")
				if in.Key == old.Key {
					t.Fatal("old binding retained")
				}
				h.restart()
				a.HeadSHA = "A3"
				write(a)
				if _, err := h.InspectRun(h.ctx, h.id.Root, &in); !errors.Is(err, ErrStale) {
					t.Fatal("CI on B masked another change to A", err)
				}
			} else {
				in := gateChoice(h, b.URL+" B")
				view, err := h.InspectRun(h.ctx, h.id.Root, nil)
				must(t, err)
				if view.Steps[0].Decision == nil || view.Steps[0].Decision.Choice != "approve" || view.Steps[len(view.Steps)-1].Name != "First" || in.Key == prior.Key {
					t.Fatal("first choice reused or receipt lost", view.Steps)
				}
				_, err = h.InspectRun(h.ctx, h.id.Root, &in)
				must(t, err)
				if next := gateChoice(h, b.URL+" B"); next.Key == old.Key || next.Key == in.Key {
					t.Fatal("second gate reused")
				}
			}
			_, err = h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
}

func TestLegacyOpenedWaitReaderRestart(t *testing.T) {
	const src = `apiVersion: ao/v1
id: team.waited@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {result: Settlement}
steps:
  - {id: opened, wait: ao.prOpened}
  - {id: design, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}
  - {id: done, wait: ao.taskCompleted}
  - end: {result: $done}
`
	spec, err := os.ReadFile("../../workflow/testdata/specification.yaml")
	must(t, err)
	p, err := flow.Compile("team.waited@1", map[string]string{"team.waited@1": src, "team.specification@1": string(spec)}, flow.SimulationRegistry())
	must(t, err)
	for _, tc := range []string{"changed", "same", "in-flight"} {
		t.Run(tc, func(t *testing.T) {
			h := fixture(t, implementation, false)
			h.launch.Plan = p
			h.start()
			cycle := flow.Revision(nil, "cycle", "run")
			head := flow.HeadSubject(nil, "url", "A")
			legacyOpenedStep(h, flow.RecordedInput{Subjects: []flow.Subject{cycle, head}, Facts: []flow.Fact{flow.Opened(cycle, "url", "A")}})
			complete := func(reply flow.Response, pins ...Pin) {
				t.Helper()
				cmd := h.view().Commands[0]
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
					r, err := current(h.ctx, q, h.id)
					if err != nil {
						return err
					}
					if err := seal(h.ctx, q, r, pins, reply.Result); err != nil {
						return err
					}
					return settle(h.ctx, q, cmd, "settled", "", reply)
				}))
				legacyOpenedStep(h, flow.RecordedInput{Responses: []flow.Response{reply}})
			}
			draft := func(c Claim, text string) flow.Ref {
				pin := h.pin(text)
				ref := pin.Ref()
				complete(flow.Response{Key: c.Effect.Key, Result: ref, Issued: &ref}, pin)
				return ref
			}
			// Capture the pre-upgrade claim directly. Current admission must
			// never dispatch these old cycle-only reservations.
			legacyClaim := func() Claim {
				t.Helper()
				v := h.view()
				cmd := v.Commands[0]
				e := v.State.Pending[cmd.Path]
				if e.Name != "specification-writer" || e.Occurrence != "" || len(e.Subjects) != 1 || e.Subjects[0] != cycle {
					t.Fatal(e)
				}
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
					_, err := q.ClaimWorkflowCommand(h.ctx, gen.ClaimWorkflowCommandParams{EffectKey: e.Key, Generation: cmd.Generation, Status: cmd.Status, NextStatus: "claimed", Expires: h.now.Add(lease).UnixMilli()})
					return err
				}))
				return Claim{Run: h.id, Version: v.Version, Effect: e, Generation: cmd.Generation + 1}
			}
			first := draft(legacyClaim(), "original")
			g := h.gate("revise")
			complete(flow.Response{Key: g.Key, Result: flow.Ref{Kind: "Decision", ID: g.Key, Fields: flow.Record{
				"actor": "operator", "choice": "revise", "notes": "X", "evidence": g.Evidence,
			}}})
			x := legacyClaim()
			var want flow.Ref
			if tc != "in-flight" {
				want = draft(x, "draft X")
			}
			h.restart()
			h.observe(Observation{Source: "upgrade"})
			v := h.view()
			var decision Decision
			for _, cmd := range v.Commands {
				if cmd.Status == "gate" {
					e := v.State.Pending[cmd.Path]
					if e.Inputs["candidate"].(flow.Ref).ID != first.ID || e.Key == g.Key {
						t.Fatal("upgrade did not recheck the first draft")
					}
					decision = Decision{Key: e.Key, RequestID: e.Key, Evidence: e.Evidence, Revision: cmd.Revision, Choice: "revise", Notes: "X"}
				}
			}
			if tc == "changed" {
				decision.Notes = "Y"
			} else if tc == "in-flight" {
				decision.Choice = "approve"
			}
			must(t, h.Decide(h.ctx, h.id, decision))
			if tc == "in-flight" {
				h.restart()
				h.write(x, "draft X")
			} else {
				if tc == "changed" {
					y := h.claim("specification-writer")
					if y.Effect.Inputs["changes"] != "Y" || y.Effect.Key == x.Effect.Key {
						t.Fatal(y.Effect)
					}
					want = h.write(y, "draft Y").Ref()
				}
				approve := h.gate("approve")
				v = h.view()
				if v.State.Pending[v.Commands[0].Path].Inputs["candidate"].(flow.Ref).ID != want.ID {
					t.Fatal("wrong draft")
				}
				must(t, h.Decide(h.ctx, h.id, approve))
			}
			h.observe(fact("taskCompleted", "Settlement", 1))
			v = h.view()
			if v.State.Outcome != "success" || len(v.State.Pending) != 0 || v.State.Replies[x.Effect.Key].Key != x.Effect.Key {
				t.Fatal("lost or stranded legacy reader", v.State.Outcome, len(v.State.Pending))
			}
			h.restart()
			_, err := h.Replay(h.ctx, h.id)
			must(t, err)
		})
	}
}

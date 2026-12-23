package workflow

import (
	"errors"
	"fmt"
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

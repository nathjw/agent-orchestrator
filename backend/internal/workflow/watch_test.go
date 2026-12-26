package workflow

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const watcher = "watcher@1"

func watching(step string) string {
	return `apiVersion: ao/v1
id: watcher@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {result: Settlement}
watch:
  - id: observe
    event: ao.prOpened
    steps:
      - ` + step + `
steps:
  - id: done
    wait: ao.taskCompleted
  - end: {result: $done}
`
}

func TestWatchCompileBoundaries(t *testing.T) {
	const call = `{id: child, call: middle@1, with: {prompt: $in.prompt, files: $in.files}}`
	src := catalogue(t)
	src[watcher] = watching(call)
	src["middle@1"] = `apiVersion: ao/v1
id: middle@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {}
steps:
  - {id: child, call: inner@1, with: {prompt: $in.prompt, files: $in.files}}
  - end: {}
`
	for _, tc := range []struct{ reason, definition string }{
		{"writer", `apiVersion: ao/v1
id: inner@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {}
steps:
  - id: assign
    agent: task.lead
    session: lead
    prompt: Work
    with: {brief: $in.prompt, files: $in.files}
    returns: Receipt
  - end: {}
`},
		{"watch", strings.Replace(watching(`{id: gate, human: Check, with: {target: $event}, choices: [accept]}`), watcher, "inner@1", 1)},
	} {
		src["inner@1"] = tc.definition
		if _, err := Compile(watcher, src, SimulationRegistry()); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("watch admitted %s: %v", tc.reason, err)
		}
	}
}

func TestWatchBoundedDecision(t *testing.T) {
	src := catalogue(t)
	src[watcher] = watching(`{id: gate, human: Check, with: {target: $event}, choices: [accept]}`)
	x := start(t, compileFixture(t, watcher, src), brief(), false)
	in := facts(a, "prOpened")
	for i := 1; i < 100; i++ {
		f := in.Facts[0]
		f.Occurrence = fmt.Sprint(i + 1)
		in.Facts = append(in.Facts, f)
	}
	d := x.step(in)
	if !d.Yield || len(d.Effects) != 64 {
		t.Fatal(d.Yield, len(d.Effects))
	}
	d = Decide(x.p, d.State, RecordedInput{Sequence: d.State.Sequence, Now: d.State.Now})
	if d.Yield || len(d.Effects) != 36 || len(d.State.Pending) != 100 {
		t.Fatal(d.Yield, len(d.Effects))
	}
}

func TestWatchChildRejected(t *testing.T) {
	src := catalogue(t)
	src[watcher] = watching(`{id: design, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}`)
	x := start(t, compileFixture(t, watcher, src), brief(), false)
	draft := x.expect(x.step(facts(a, "prOpened")), "specification-writer")[0]
	gate := x.send(reply(draft, ref("Artifact", "proposal"))).Effects[0]
	d := x.send(x.gate(gate, "reject", ""))
	x.expect(d)
	if len(d.State.Failures) != 1 || len(d.State.Pending) != 0 {
		t.Fatal(d.Transitions)
	}
	if len(d.HandlerFailures) != 1 || d.HandlerFailures[0].Occurrence != draft.Occurrence || d.State.Failures[d.HandlerFailures[0].Path] != "rejected" {
		t.Fatal("rejection lost its handler occurrence", d.HandlerFailures)
	}
	exit := d.State.HandlerExits[d.HandlerFailures[0].Path]
	if d.State.Exit != nil || exit == nil || exit.Location.Occurrence != draft.Occurrence || exit.Workflow != spec || exit.Location.Round != 1 || exit.Reason == "" {
		t.Fatal("wrong handler ending", exit)
	}
	d = x.step(facts(a, "taskCompleted"))
	x.expect(d)
	if d.State.Outcome != "" || !slices.ContainsFunc(d.Waits, func(w Transition) bool { return w.Reason == "rejected" }) {
		t.Fatal(d.Waits, d.State.Outcome)
	}
}

func TestWatchReservationAfterBlock(t *testing.T) {
	p := compileFixture(t, implementation, catalogue(t))
	for _, timeout := range []bool{false, true} {
		x := start(t, p, brief(), false)
		ci := x.expect(x.step(facts(a, "ciFailure", "feedbackReady")), "ao.sendCI")[0]
		in := facts(a, "ciFailure")
		in.Facts[0].Check = Check{State: Blocked, Reason: "disabled"}
		in.Facts[0].Value = nil
		if timeout {
			in.Now = ci.Deadline
		} else {
			in.Responses = []Response{ack(ci)}
		}
		d := x.step(in)
		if _, stuck := x.s.Pending[ci.Path]; stuck {
			t.Errorf("timeout=%v: CI still pending", timeout)
			continue
		}
		if timeout && x.s.Failures[ci.Path] != "timeout" {
			t.Fatal(x.s.Failures)
		}
		feedback := x.expect(d, "ao.sendFeedback")[0]
		x.expect(x.send(ack(feedback)))
		if !timeout {
			x.expect(x.step(facts(a, "ciFailure")))
			continue
		}
		// CI stays disabled. The timeout remains an obligation across wakes.
		for _, event := range []string{"completionCandidate", "mergeEligible", "taskCompleted"} {
			blocked := x.step(facts(a, event))
			x.expect(blocked)
			if x.s.Outcome != "" || !slices.ContainsFunc(blocked.Waits, func(w Transition) bool { return w.Path == ci.Path && w.Reason == "timeout" }) {
				t.Errorf("%s lost the timeout: outcome %q, waits %v", event, x.s.Outcome, blocked.Waits)
			}
		}
		x.expect(x.step(facts(bHead, "mergeEligible")), "ao.merge")
	}
}

func TestWaitContinuation(t *testing.T) {
	src := catalogue(t)
	src["head@1"] = `apiVersion: ao/v1
id: head@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {}
outputs: {target: Change}
steps:
  - {id: opened, wait: ao.prOpened}
  - end: {target: $opened}
`
	src[watcher] = `apiVersion: ao/v1
id: watcher@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {}
outputs: {target: Change}
steps:
  - {id: opened, call: head@1, with: {}}
  - {id: selected, transform: {head: $opened.target}}
  - {id: gate, human: Approve, with: {target: $selected.head}, choices: [approve]}
  - end: {target: $selected.head}
`
	x := start(t, compileFixture(t, watcher, src), Record{}, false)
	gate := x.expect(x.step(facts(a, "prOpened")), "Approve")[0]
	if !slices.Equal(gate.Subjects, []Subject{a}) {
		t.Error("missing wait subjects")
	}
	in := facts(bHead, "prOpened")
	in.Responses = []Response{x.gate(gate, "approve", "")}
	d := x.step(in)
	if x.s.Outcome != "" || len(d.Late) != 1 {
		t.Fatal("stale approval advanced", x.s.Outcome, d.Late)
	}
	next := x.expect(d, "Approve")[0]
	if next.Key == gate.Key || !slices.Equal(next.Subjects, []Subject{bHead}) || next.Inputs["target"].(Record)["head"] != "B" {
		t.Fatal(next)
	}
	x.expect(x.send(x.gate(gate, "approve", "")))
	if x.s.Outcome != "" {
		t.Fatal("late approval")
	}
	x.expect(x.send(x.gate(next, "approve", "")))
	if x.s.Outcome != "success" {
		t.Fatal(x.s.Outcome)
	}
}

func TestBlockedWatchSettlesWithoutAdvancing(t *testing.T) {
	src := catalogue(t)
	src[watcher] = watching(`{id: design, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}`)
	x := start(t, compileFixture(t, watcher, src), brief(), false)
	draft := x.expect(x.step(facts(a, "prOpened")), "specification-writer")[0]
	in := facts(a, "prOpened")
	in.Facts[0].Check = Check{State: Unknown, Reason: "unavailable"}
	in.Facts[0].Value = nil
	in.Responses = []Response{reply(draft, ref("Artifact", "pinned"))}
	x.expect(x.step(in))
	if len(x.s.Pending) != 0 || x.s.Results[draft.Path].(Ref).ID != "pinned" {
		t.Fatal(x.s.Pending)
	}
	x.expect(x.send())
	d := x.step(facts(a, "prOpened"))
	if len(d.Effects) != 1 || d.Effects[0].Kind != "human" || d.Effects[0].Inputs["candidate"].(Ref).ID != "pinned" {
		t.Fatal(d.Effects)
	}
}

func TestWatchMarkerDependsOnParentWait(t *testing.T) {
	src := catalogue(t)
	src[watcher] = `apiVersion: ao/v1
id: watcher@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {}
outputs: {}
steps:
  - {id: opened, wait: ao.prOpened}
  - {id: checked, call: check@1, with: {head: $opened}}
  - {id: done, wait: ao.taskCompleted}
  - end: {}
`
	src["check@1"] = `apiVersion: ao/v1
id: check@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {head: Change}
outputs: {}
watch:
  - id: verify
    event: ao.queueAttention
    steps:
      - {id: check, call: approval@1, with: {head: $in.head}}
steps:
  - end: {}
`
	src["approval@1"] = `apiVersion: ao/v1
id: approval@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {head: Change}
outputs: {}
steps:
  - {id: gate, human: Verify, with: {head: $in.head}, choices: [approve, reject]}
  - if: {eq: [$gate.choice, reject]}
    then:
      - end: rejected
  - end: {}
`
	p := compileFixture(t, watcher, src)
	for _, tc := range []struct {
		choice           string
		replaceAttention bool
	}{
		{"approve", false}, {"reject", false}, {"approve", true},
	} {
		choice := tc.choice
		name := choice
		if tc.replaceAttention {
			name += "/new attention"
		}
		t.Run(name, func(t *testing.T) {
			x := start(t, p, Record{}, false)
			x.expect(x.step(facts(Subject{"queue", 1, "request"}, "queueAttention")))
			first := x.expect(x.step(facts(a, "prOpened")), "Verify")[0]
			x.expect(x.send(x.gate(first, choice, "")))
			if (len(x.s.Failures) > 0) != (choice == "reject") {
				t.Fatal(x.s.Failures)
			}
			x.expect(x.send())
			in := facts(bHead, "prOpened")
			if tc.replaceAttention {
				// The new invocation immediately reaches end, but must still
				// admit attention arriving alongside the replacement head.
				attention := facts(Subject{"queue", 2, "replacement"}, "queueAttention")
				in.Subjects = append(in.Subjects, attention.Subjects...)
				in.Facts = append(in.Facts, attention.Facts...)
			}
			next := x.expect(x.step(in), "Verify")[0]
			if first.Key == next.Key || next.Inputs["head"].(Record)["head"] != "B" || len(x.s.Failures) != 0 {
				t.Fatal(next, x.s.Failures)
			}
			x.expect(x.step(facts(bHead, "taskCompleted")))
			if x.s.Outcome != "" {
				t.Fatal("settled before the new approval")
			}
			x.expect(x.send(x.gate(next, "approve", "")))
			if x.s.Outcome != "success" {
				t.Fatal(x.s.Outcome)
			}
		})
	}
}

func TestWatchSignalBatch(t *testing.T) {
	src := map[string]string{watcher: `apiVersion: ao/v1
id: watcher@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {items: "Text[]"}
outputs: {}
signals: {report: "Text[]"}
watch:
  - id: send
    event: ao.prOpened
    steps:
      - {emit: report, value: {concat: [$in.items, $in.items]}}
steps:
  - {id: done, wait: ao.taskCompleted}
  - end: {}
`}
	p := compileFixture(t, watcher, src)
	items := make([]any, 1024)
	for i := range items {
		items[i] = "test"
	}
	x := start(t, p, Record{"items": items}, false)
	in := facts(a, "prOpened")
	in.Sequence = 1
	const count = 193
	for i := 1; i < count; i++ {
		f := in.Facts[0]
		f.Occurrence = fmt.Sprint(i + 1)
		in.Facts = append(in.Facts, f)
	}
	// Inspect expansion before dispatch, which separately limits emitted signals.
	r := round{Decision: Decision{State: x.s.clone()}, plan: p, budget: 64}
	for _, fact := range in.Facts {
		r.observations = append(r.observations, observation{Fact: fact, Sequence: 1, HasValue: true})
	}
	frame := invocation{round: &r, path: "$", root: true, passive: true}
	frame.run(p.root, x.s.Inputs)
	if len(r.queue) != 64 || !r.Yield {
		t.Errorf("expanded %d signals before dispatch, yield %v", len(r.queue), r.Yield)
	}
	seen := map[string]bool{}
	for i := 0; i < 6; i++ {
		d := Decide(p, x.s, in)
		if len(d.Signals) > 64 {
			t.Fatal(len(d.Signals))
		}
		for _, signal := range d.Signals {
			if seen[signal.Path] || len(signal.Value.([]any)) != 2*len(items) {
				t.Fatal(signal.Path)
			}
			seen[signal.Path] = true
		}
		x.s = d.State
		if !d.Yield {
			if len(seen) != count {
				t.Fatalf("delivered %d signals", len(seen))
			}
			if again := Decide(p, x.s, in); len(again.Signals) != 0 || again.Yield {
				t.Fatal("duplicate delivery")
			}
			return
		}
	}
	t.Fatal("failed to drain bounded signal batch")
}

func TestGuardedSignalBatch(t *testing.T) {
	x := start(t, compileFixture(t, implementation, catalogue(t)), brief(), false)
	in := facts(a, "readyForHuman")
	in.Sequence = 1
	for i := 1; i < 66; i++ {
		f := in.Facts[0]
		f.Occurrence = fmt.Sprint(i + 1)
		in.Facts = append(in.Facts, f)
	}
	seen := map[string]bool{}
	for range in.Facts {
		d := Decide(x.p, x.s, in)
		if !d.Yield || len(d.Signals) != 1 || seen[d.Signals[0].Key] {
			t.Fatal("expected one new guarded signal per decision", len(d.Signals))
		}
		seen[d.Signals[0].Key] = true
		x.s = d.State
	}
	if d := Decide(x.p, x.s, in); d.Yield || len(d.Signals) != 0 {
		t.Fatal("failed to settle guarded signal batch")
	}
}

func TestGuardedSignalMixedSequences(t *testing.T) {
	p := compileFixture(t, implementation, catalogue(t))
	for _, withReceipt := range []bool{true, false} {
		t.Run(fmt.Sprintf("completion_receipt=%t", withReceipt), func(t *testing.T) {
			x := start(t, p, brief(), false)
			fresh := facts(a, "allMerged")
			fresh.Facts[0].Occurrence = "B"
			fresh.Facts[0].Value = ref("MergeProof", "B")
			fresh.Facts[0].Order = 1
			older := facts(a, "allMerged")
			older.Facts[0].Occurrence = "A"
			older.Facts[0].Value = ref("MergeProof", "A")
			if withReceipt {
				completion := x.expect(x.step(facts(a, "completionCandidate")), "ao.requestCompletion")[0]
				fresh.Responses = []Response{ack(completion)}
			} else {
				x.expect(x.send())
				older.Hold = "paused"
			}
			d := x.step(older)
			x.expect(d)
			if len(d.Signals) != 0 || d.Yield {
				t.Fatal("premature delivery", d.Signals)
			}
			// The completion handler runs after the signal handler. Its receipt
			// invalidates A while leaving the current sequence's B eligible.
			fresh.Sequence, fresh.Now = 3, 3
			d = x.step(fresh)
			want := []string{"B"}
			if !withReceipt {
				want = []string{"A", "B"}
			}
			for _, id := range want {
				x.expect(d)
				if len(d.Signals) != 1 || d.Signals[0].Name != "merged" || d.Signals[0].Value.(Ref).ID != id || !d.Yield {
					t.Fatalf("want %s once, got signals %v, yield %v, waits %v", id, d.Signals, d.Yield, d.Waits)
				}
				d = Decide(p, d.State, fresh)
			}
			if len(d.Signals) != 0 || len(d.Effects) != 0 || d.Yield {
				t.Fatal("unexpected continuation", d.Signals, d.Effects)
			}
			if duplicate := Decide(p, d.State, fresh); len(duplicate.Signals) != 0 || len(duplicate.Transitions) != 0 || duplicate.Yield {
				t.Fatal("duplicate wake advanced")
			}
		})
	}
}

func TestOpenedGateWithoutHeadIsReissued(t *testing.T) {
	src := catalogue(t)
	src[watcher] = watching(`{id: gate, human: Check, with: {target: $event}, choices: [accept]}`)
	x := start(t, compileFixture(t, watcher, src), brief(), false)
	head := HeadSubject(nil, "url", "A")
	cycle := Revision(nil, "cycle", "run")
	in := RecordedInput{Subjects: []Subject{cycle, head}, Facts: []Fact{Opened(cycle, "url", "A", "base")}}
	old := x.expect(x.step(in), "Check")[0]
	old.Subjects, old.Key = []Subject{cycle}, "old-cycle-only-key"
	x.s.Pending[old.Path] = old
	if x.s.GateSourceCurrent(old) {
		t.Fatal("unpinned gate eligible")
	}
	in.Responses = []Response{x.gate(old, "accept", "")}
	d := x.step(in)
	next := x.expect(d, "Check")[0]
	if len(d.Late) != 1 || !slices.Contains(next.Subjects, head) || !x.s.GateSourceCurrent(next) {
		t.Fatal("gate was not refreshed", next)
	}
}

func openedWait(t *testing.T) *simulation {
	src := catalogue(t)
	src[watcher] = `apiVersion: ao/v1
id: watcher@1
types: {Change: {url: Text, repository: Text, head: Text, base: Text}}
inputs: {}
outputs: {target: Change}
steps:
  - {id: opened, wait: ao.prOpened}
  - {id: gate, human: Check, with: {target: $opened}, choices: [accept]}
  - end: {target: $opened}
`
	return start(t, compileFixture(t, watcher, src), Record{}, false)
}

func TestOpenedWaitRefreshesDecisionWithinCycle(t *testing.T) {
	x := openedWait(t)
	cycle := Revision(nil, "cycle", "run")
	opened := func(sha string) RecordedInput {
		head := HeadSubject(x.s.Subjects, "url", sha)
		return RecordedInput{Subjects: []Subject{cycle, head}, Facts: []Fact{Opened(cycle, "url", sha, "base")}}
	}
	first := x.expect(x.step(opened("A")), "Check")[0]
	in := opened("B")
	in.Responses = []Response{x.gate(first, "accept", "")}
	d := x.step(in)
	next := x.expect(d, "Check")[0]
	if first.Key == next.Key || len(d.Late) != 1 || !slices.Contains(next.Subjects, in.Subjects[1]) {
		t.Fatal("wait reused the previous head", d)
	}
}

func TestOpenedWaitSwitchesToOpenSibling(t *testing.T) {
	x := openedWait(t)
	cycle := Revision(nil, "cycle", "run")
	heads := []Subject{HeadSubject(nil, "first", "A"), HeadSubject(nil, "second", "B")}
	in := RecordedInput{Subjects: []Subject{cycle, heads[0], heads[1]}, Facts: []Fact{Opened(cycle, "first", "A", "base"), Opened(cycle, "second", "B", "base")}}
	gate := x.expect(x.step(in), "Check")[0]
	if slices.Contains(gate.Subjects, heads[1]) {
		heads[0], heads[1] = heads[1], heads[0]
	}
	closeHead := func(head Subject) Decision {
		return x.step(RecordedInput{Subjects: []Subject{Revision(x.s.Subjects, head.Scope, "closed/"+head.Identity)}})
	}
	next := x.expect(closeHead(heads[0]), "Check")[0]
	if !slices.Contains(next.Subjects, heads[1]) || gate.Key == next.Key {
		t.Fatal(next)
	}
	d := closeHead(heads[1])
	x.expect(d)
	if !d.Obligations || len(d.Waits) != 1 || d.Waits[0].Reason != "awaiting ao.prOpened" {
		t.Fatal(d.Waits, d.Obligations)
	}
}

const specificationGate = "Is this specification ready to use?"

func openDraft(t *testing.T) (*simulation, Effect) {
	t.Helper()
	src := catalogue(t)
	src[watcher] = watching(`{id: design, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}`)
	x := start(t, compileFixture(t, watcher, src), brief(), false)
	return x, x.expect(x.step(draftHead(x, "A")), "specification-writer")[0]
}

func draftHead(x *simulation, sha string) RecordedInput {
	cycle := Revision(nil, "cycle", "run")
	return RecordedInput{Subjects: []Subject{cycle, HeadSubject(x.s.Subjects, "url", sha)}, Facts: []Fact{Opened(cycle, "url", sha, "base")}}
}

func reviseDraft(t *testing.T) (*simulation, Effect) {
	t.Helper()
	x, draft := openDraft(t)
	gate := x.expect(x.send(reply(draft, ref("Artifact", "original"))), specificationGate)[0]
	return x, x.expect(x.send(x.gate(gate, "revise", "X")), "specification-writer")[0]
}

func TestClosedOpenedWatchDrainsIssuedReader(t *testing.T) {
	for _, tc := range []string{"first", "revised", "skipped", "timeout"} {
		t.Run(tc, func(t *testing.T) {
			startDraft := reviseDraft
			if tc == "first" {
				startDraft = openDraft
			}
			x, draft := startDraft(t)
			done := facts(Subject{"task", 1, "done"}, "taskCompleted")
			if tc == "skipped" {
				gate := x.expect(x.step(draftHead(x, "B")), specificationGate)[0]
				done.Responses = []Response{x.gate(gate, "approve", "")}
			} else {
				done.Subjects = append(done.Subjects, Revision(x.s.Subjects, "pr/url", "closed/A"))
			}
			x.expect(x.step(done))
			if x.s.Outcome != "" || len(x.s.Pending) != 1 || x.s.Pending[draft.Path].Key != draft.Key {
				t.Fatal("lost the outstanding reader")
			}
			if tc == "timeout" {
				x.expect(x.step(RecordedInput{Now: draft.Deadline}))
			} else {
				x.expect(x.send(reply(draft, ref("Artifact", "issued"))))
				if x.s.Replies[draft.Key].Key != draft.Key {
					t.Fatal("lost the reader receipt")
				}
			}
			if x.s.Outcome != "success" || len(x.s.Pending) != 0 {
				t.Fatal("reader should settle without a new gate", x.s.Outcome, len(x.s.Pending))
			}
		})
	}
}

func TestOpenedWatchRebuildsReaderInputs(t *testing.T) {
	for _, tc := range []string{"changed", "unchanged", "in-flight", "returned-early"} {
		t.Run(tc, func(t *testing.T) {
			x, draft := reviseDraft(t)
			old := reply(draft, ref("Artifact", "draft-X"))
			if tc == "changed" || tc == "unchanged" {
				x.expect(x.send(old), specificationGate)
			}
			gate := x.expect(x.step(draftHead(x, "B")), specificationGate)[0]
			if gate.Inputs["candidate"].(Ref).ID != "original" {
				t.Fatal("first draft changed")
			}
			if tc == "returned-early" {
				x.expect(x.send(old))
				if _, ok := x.s.Pending[draft.Path]; ok {
					t.Fatal("reply stranded behind the refreshed gate")
				}
			}
			if tc == "unchanged" {
				next := x.expect(x.send(x.gate(gate, "revise", "X")), specificationGate)[0]
				if next.Inputs["candidate"].(Ref).ID != "draft-X" {
					t.Fatal(next.Inputs)
				}
				return
			}
			d := x.send(x.gate(gate, "revise", "Y"))
			if tc == "in-flight" {
				x.expect(d)
				d = x.send(old)
			}
			writer := x.expect(d, "specification-writer")[0]
			if writer.Path != draft.Path || writer.Key == draft.Key || writer.Inputs["changes"] != "Y" || writer.Inputs["previous"].(Ref).ID != "original" {
				t.Fatal(writer)
			}
			next := x.expect(x.send(reply(writer, ref("Artifact", "draft-Y"))), specificationGate)[0]
			if next.Inputs["candidate"].(Ref).ID != "draft-Y" || x.s.Replies[draft.Key].Result.(Ref).ID != "draft-X" {
				t.Fatal("draft or history mismatch", next.Inputs)
			}
		})
	}
}

func TestOpenedWatchReaderReceiptFences(t *testing.T) {
	for _, tc := range []string{"late", "unverified", "retry", "timeout"} {
		t.Run(tc, func(t *testing.T) {
			x, draft := reviseDraft(t)
			if tc == "timeout" {
				x.expect(x.step(RecordedInput{Now: draft.Deadline}))
			}
			gate := x.expect(x.step(draftHead(x, "B")), specificationGate)[0]
			response := reply(draft, ref("Artifact", "obsolete"))
			switch tc {
			case "late":
				response.Received = draft.Deadline
			case "unverified":
				response.Issued = nil
			case "retry":
				response = Response{Key: draft.Key, Failure: "not accepted", Retryable: true}
			}
			d := x.step(RecordedInput{Responses: []Response{response}, Now: response.Received})
			x.expect(d)
			if tc == "late" && len(d.Late) != 1 {
				t.Fatal("lost late receipt")
			}
			d = x.send(x.gate(gate, "revise", "X"))
			if tc == "retry" {
				retry := x.expect(d, "specification-writer")[0]
				if retry.Key == draft.Key || retry.Attempt != 2 {
					t.Fatal(retry)
				}
				gate = x.expect(x.step(draftHead(x, "C")), specificationGate)[0]
				x.expect(x.send(Response{Key: retry.Key, Failure: "not accepted", Retryable: true}))
				d = x.send(x.gate(gate, "revise", "X"))
			}
			x.expect(d)
			if x.s.Failures[draft.Path] == "" || len(x.s.Pending) != 0 {
				t.Fatal("invalid receipt reused or reader reissued", x.s.Pending)
			}
			gate = x.expect(x.step(draftHead(x, "D")), specificationGate)[0]
			writer := x.expect(x.send(x.gate(gate, "revise", "Y")), "specification-writer")[0]
			if writer.Attempt != 1 || writer.Inputs["changes"] != "Y" || writer.Key == draft.Key {
				t.Fatal("failure for X leaked into Y", writer)
			}
			x.expect(x.send(reply(writer, ref("Artifact", "draft-Y"))), specificationGate)
			gate = x.expect(x.step(draftHead(x, "E")), specificationGate)[0]
			x.expect(x.send(x.gate(gate, "revise", "X")))
			if x.s.Failures[draft.Path] == "" {
				t.Fatal("lost the failure for X")
			}
		})
	}
}

func TestOpenedWatchJoinsOnlyMatchingApprovals(t *testing.T) {
	src := catalogue(t)
	src[watcher] = strings.Replace(watching(`id: approvals
        join: all
        parallel:
          - {id: first, human: First, with: {target: $event}, choices: [approve]}
          - {id: second, human: Second, with: {target: $event}, choices: [approve]}
      - {emit: opened, value: $event}`), "watch:", "signals: {opened: Change}\nwatch:", 1)
	x := start(t, compileFixture(t, watcher, src), brief(), false)
	cycle := Revision(nil, "cycle", "run")
	change := func(sha string) RecordedInput {
		return RecordedInput{Subjects: []Subject{cycle, HeadSubject(x.s.Subjects, "url", sha)}, Facts: []Fact{Opened(cycle, "url", sha, "base")}}
	}
	a := x.expect(x.step(change("A")), "First", "Second")
	x.expect(x.send(x.gate(a[0], "approve", "")))
	next := change("B")
	next.Responses = []Response{x.gate(a[1], "approve", "")}
	d := x.step(next)
	b := x.expect(d, "First", "Second")
	if len(d.Late) != 1 || x.s.Replies[a[0].Key].Key != a[0].Key {
		t.Fatal("old vote was applied or its history was lost")
	}
	for _, gate := range b {
		if !slices.Contains(gate.Subjects, next.Subjects[1]) {
			t.Fatal("missing B dependency", gate)
		}
	}
	d = x.send(x.gate(b[1], "approve", ""))
	if len(d.Signals) != 0 || len(x.s.Pending) != 1 {
		t.Fatal("mixed decisions", d.Signals)
	}
	d = x.send(x.gate(b[0], "approve", ""))
	if len(d.Signals) != 1 || d.Signals[0].Name != "opened" || !slices.Equal(d.Signals[0].Subjects, []Subject{cycle}) {
		t.Fatal("expected one cycle signal", d.Signals)
	}
	x.expect(x.send())
	d = x.step(change("C"))
	if len(d.Signals) != 0 || len(x.s.Pending) != 0 {
		t.Fatal("completed occurrence reopened", d.Signals, x.s.Pending)
	}
}

func TestOpenedWaitBaseRefresh(t *testing.T) {
	x := openedWait(t)
	cycle := Revision(nil, "cycle", "run")
	in := RecordedInput{Subjects: []Subject{cycle, HeadSubject(nil, "url", "A")}, Facts: []Fact{Opened(cycle, "url", "A", "base")}}
	first := x.expect(x.step(in), "Check")[0]
	in.Facts = []Fact{Opened(cycle, "url", "A", "new-base")}
	in.Responses = []Response{x.gate(first, "accept", "")}
	d := x.step(in)
	next := x.expect(d, "Check")[0]
	if next.Key == first.Key || len(d.Late) != 1 || next.Inputs["target"].(Record)["base"] != "new-base" || x.s.GateSourceCurrent(first) {
		t.Fatal("stale decision accepted")
	}
}

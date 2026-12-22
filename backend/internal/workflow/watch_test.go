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
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {}
steps:
  - {id: child, call: inner@1, with: {prompt: $in.prompt, files: $in.files}}
  - end: {}
`
	for _, tc := range []struct{ reason, definition string }{
		{"writer", `apiVersion: ao/v1
id: inner@1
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
		x.expect(x.step(facts(a, "ciFailure")))
	}
}

func TestWaitContinuation(t *testing.T) {
	src := catalogue(t)
	src["head@1"] = `apiVersion: ao/v1
id: head@1
inputs: {}
outputs: {target: Head}
steps:
  - {id: opened, wait: ao.prOpened}
  - end: {target: $opened}
`
	src[watcher] = `apiVersion: ao/v1
id: watcher@1
inputs: {}
outputs: {target: Head}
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
	if next.Key == gate.Key || !slices.Equal(next.Subjects, []Subject{bHead}) || next.Inputs["target"].(Ref).ID != "B-ao.prOpened" {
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

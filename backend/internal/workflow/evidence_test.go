package workflow

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestEngineDeliveryParity(t *testing.T) {
	var cases []struct {
		Name, Assignment string
		Policy           DeliveryPolicy
		Facts            DeliveryFacts
		Targets          []string
	}
	data, err := os.ReadFile("testdata/delivery.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	p := compileFixture(t, implementation, catalogue(t))
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			x := start(t, p, brief(), false)
			c := EvaluateImplementation(tc.Facts, tc.Policy, nil, time.Time{}, false)
			offer := "readyForHuman"
			if tc.Policy.AutoMerge {
				offer = "allMerged"
			}
			in := facts(a, offer)
			in.Facts[0].Check = c.Guard(in.Facts[0].Name, "", "")
			first := ""
			for i, pr := range tc.Facts.PRs {
				sub := Subject{Scope: pr.URL, Identity: pr.HeadSHA, Version: 1}
				item := facts(sub, "mergeEligible")
				in.Subjects = append(in.Subjects, sub)
				f := item.Facts[0]
				f.Order = i
				f.Check = c.Guard(f.Name, pr.URL, pr.HeadSHA)
				in.Facts = append(in.Facts, f)
				if first == "" && strings.Contains(tc.Targets[i], " ready/") {
					first = pr.URL
				}
			}
			d := x.step(in)
			if first == "" {
				x.expect(d)
			} else {
				e := x.expect(d, "ao.merge")[0]
				if e.Subjects[0].Scope != first {
					t.Fatal(e)
				}
			}
			if (len(d.Signals) > 0) != strings.HasPrefix(tc.Assignment, "ready/") {
				t.Fatal(d.Signals, d.Waits)
			}
			if c.Guard("ao.completionCandidate", "", "").OK() {
				t.Fatal("offer cannot prove completion")
			}
		})
	}
}

func TestFences(t *testing.T) {
	p := compileFixture(t, implementation, catalogue(t))
	x := start(t, p, brief(), false)
	in := facts(a, "taskCompleted")
	in.Facts[0].Check = Check{State: Unknown, Reason: "shutdown_unknown"}
	d := x.step(in)
	x.expect(d)
	if d.Waits[0].Reason != "shutdown_unknown" {
		t.Fatal(d.Waits)
	}
	in.Sequence = x.s.Sequence
	in.Now = x.s.Now
	duplicate := Decide(p, x.s, in)
	if canonical(duplicate.State) != canonical(x.s) || len(duplicate.Transitions) > 0 || duplicate.Yield {
		t.Fatal(duplicate)
	}
	held := facts(a, "ciFailure")
	held.Hold = "locked"
	x.expect(x.step(held))
	e := x.expect(x.send(), "ao.sendCI")[0]
	stop := facts(bHead, "mergeEligible")
	stop.Stop = "cancelled"
	stop.Responses = []Response{ack(e)}
	d = x.step(stop)
	x.expect(d)
	if x.s.Outcome != "stopped" || len(x.s.Pending) > 0 || len(d.Signals) > 0 {
		t.Fatal(x.s)
	}
	x.expect(x.step(facts(bHead, "mergeEligible")))
	x = start(t, p, brief(), false)
	x.expect(x.step(facts(a, "taskCompleted")))
	if x.s.Outcome != "success" {
		t.Fatal(x.s)
	}

	for _, late := range []bool{false, true} {
		x = start(t, p, brief(), true)
		e = x.expect(x.send(), "task.lead")[0]
		receipt := ack(e)
		receipt.Received = e.Deadline
		if !late {
			receipt.Received--
		}
		x.expect(x.step(RecordedInput{Now: e.Deadline, Responses: []Response{receipt}}))
		if (x.s.Failures[e.Path] == "timeout") != late {
			t.Fatal(x.s)
		}
	}
}

func TestGateAndHeadChange(t *testing.T) {
	src := catalogue(t)
	src[implementation] = strings.Replace(Implementation, `      - action: ao.merge
        with: {target: $event}`, `      - id: qa
        human: Verify this target
        with: {target: $event}
        choices: [approve, reject]
      - if: {eq: [$qa.choice, approve]}
        then:
          - action: ao.merge
            with: {target: $event}`, 1)
	p := compileFixture(t, implementation, src)
	x := start(t, p, brief(), false)
	gate := x.expect(x.step(facts(a, "mergeEligible")), "Verify this target")[0]
	in := facts(bHead, "mergeEligible")
	in.Responses = []Response{x.gate(gate, "approve", "")}
	next := x.expect(x.step(in), "Verify this target")[0]
	if next.Key == gate.Key || next.Evidence == gate.Evidence {
		t.Fatal(next)
	}
	x.expect(x.send(x.gate(gate, "approve", "")))
	x.expect(x.send(x.gate(next, "reject", "")))
	x.expect(x.step(facts(bHead, "mergeEligible")))
	x = start(t, p, brief(), false)
	gate = x.step(in).Effects[0]
	merge := x.expect(x.send(x.gate(gate, "approve", "")), "ao.merge")[0]
	if merge.Subjects[0] != bHead || !slices.Equal(merge.Gates, []string{gate.Key}) {
		t.Fatal(merge)
	}
	x = start(t, p, brief(), false)
	gate = x.step(facts(a, "mergeEligible")).Effects[0]
	unavailable := facts(a, "mergeEligible")
	unavailable.Facts[0].Check = Check{State: Unknown, Reason: "unavailable"}
	unavailable.Facts[0].Value = nil
	x.expect(x.step(unavailable))
	conflict := facts(a, "mergeEligible")
	conflict.Facts[0].Value = ref("MergeTarget", "B")
	conflict.Responses = []Response{x.gate(gate, "approve", "")}
	d := x.step(conflict)
	x.expect(d)
	if len(d.Waits) != 1 || !strings.Contains(d.Waits[0].Reason, "conflicting occurrence") {
		t.Fatal(d.Waits)
	}
	x.expect(x.step(facts(a, "mergeEligible")))

}

func TestStalePanel(t *testing.T) {
	x := start(t, compileFixture(t, custom, catalogue(t)), func() Record { m := brief(); m["plan"] = file; return m }(), false)
	e := x.expect(x.step(facts(a, "reviewTarget")), "ao.reserveReview")[0]
	pass := Ref{"ReviewPass", "pass-A", Record{"head": ref("Head", "A"), "diff": file, "source": source}}
	es := x.expect(x.send(reply(e, pass)), readers...)
	for i := range 3 {
		x.expect(x.send(reply(es[i], review(i, true))))
	}
	in := facts(bHead, "reviewTarget")
	in.Responses = []Response{reply(es[3], review(3, true))}
	x.expect(x.step(in), "ao.reserveReview")
	x.expect(x.step(facts(a, "reviewTarget")))
}

func TestSimultaneousAndStaleEffects(t *testing.T) {
	p := compileFixture(t, implementation, catalogue(t))
	x := start(t, p, brief(), false)
	in := facts(a, "mergeEligible", "readyForHuman", "feedbackReady", "stackConflict", "ciFailure", "completionCandidate")
	in.Sequence = 1
	first := Decide(p, x.s, in)
	slices.Reverse(in.Facts)
	second := Decide(p, x.s, in)
	if canonical(first) != canonical(second) {
		t.Fatal("observation order changed decisions")
	}
	if len(first.Signals) > 0 {
		t.Fatal("premature signal")
	}
	ci := x.expect(first, "ao.sendCI")[0]
	x.s = first.State
	x.expect(x.step(in))
	in = facts(bHead, "ciFailure")
	in.Responses = []Response{ack(ci)}
	d := x.step(in)
	next := x.expect(d, "ao.sendCI")[0]
	if len(d.Late) != 1 || d.Late[0].Key != ci.Key || next.Key == ci.Key {
		t.Fatal(d)
	}
	x.expect(x.send(ack(next)))
	x.expect(x.step(in))
	in.Facts[0].Occurrence = "rerun"
	rerun := x.expect(x.step(in), "ao.sendCI")[0]
	if rerun.Key == next.Key {
		t.Fatal("rerun suppressed")
	}
}

func TestBoundedContinuationAndTypedFact(t *testing.T) {
	const id = "test@1"
	src := "apiVersion: ao/v1\nid: test@1\ninputs: {}\noutputs: {value: Text}\nsteps:\n"
	for i := range 80 {
		src += fmt.Sprintf("  - {id: n%d, transform: {ok: true}}\n", i)
	}
	src += `  - {id: flag, wait: test.enabled}
  - if: {eq: [$flag, false]}
    then:
      - end: {value: $$literal}
    else:
      - end: rejected
`
	r := SimulationRegistry()
	r.Facts["test.enabled"] = FactSpec{Version: 1, Subject: "test", Occurrence: "check", Result: "Bool", Admission: "test"}
	p, err := Compile(id, map[string]string{id: src}, r)
	if err != nil {
		t.Fatal(err)
	}
	x := start(t, p, Record{}, false)
	in := RecordedInput{Sequence: 1, Now: 1, Subjects: []Subject{a}, Facts: []Fact{{Name: "test.enabled", Occurrence: "check", Subjects: []Subject{a}, Check: Check{State: Unknown, Reason: "unavailable"}}}}
	d := x.step(in)
	if !d.Yield || len(d.Transitions) != 64 {
		t.Fatal(d)
	}
	d = Decide(p, d.State, in)
	if d.Yield || d.State.Outcome != "" || d.Waits[0].Reason != "unavailable" {
		t.Fatal(d)
	}
	in.Sequence++
	in.Facts[0].Check.State = Ready
	in.Facts[0].Value = false
	d = Decide(p, d.State, in)
	if d.State.Outputs["value"] != "$literal" {
		t.Fatal(d)
	}
}

func TestLaunchAndImportBoundaries(t *testing.T) {
	for _, src := range []string{strings.Repeat("x", maxBytes+1), "a: x\n---\nb: y", "a: &value x\nb: *value", "a: null", "a: !tag hi"} {
		if _, err := Import(src); err == nil {
			t.Fatal("unsafe YAML accepted")
		}
	}
	src := catalogue(t)
	p := compileFixture(t, design, src)
	if _, err := Start(p, "run", brief(), Record{"assign": true}, 0); err == nil {
		t.Fatal("missing source")
	}
	p = compileFixture(t, implementation, src)
	for _, in := range []Record{
		{"prompt": "no files"},
		{"prompt": "forged", "files": []any{Record{"Kind": "Artifact", "ID": "file"}}},
		{"prompt": strings.Repeat("x", maxBytes), "files": []any{}},
	} {
		if _, err := Start(p, "run", in, Record{"assign": true}, 0); err == nil {
			t.Fatal("invalid launch")
		}
	}
	src[implementation] = strings.NewReplacer("prompt: Text", "prompt: Text\n  proof: ReadyProof", "emit: ready, value: $event", "emit: ready, value: $in.proof").Replace(Implementation)
	if _, err := Compile(implementation, src, SimulationRegistry()); err == nil {
		t.Fatal("forged offer")
	}
}

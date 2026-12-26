package workflow

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func TestResearch(t *testing.T) {
	p := compileFixture(t, research, catalogue(t))
	for mask := range 8 {
		in := brief()
		if mask&4 == 0 {
			in["files"] = []any{}
		}
		if mask&4 == 0 {
			if _, err := Start(p, "empty", in, Record{"assign": true}, 0); err == nil {
				t.Fatal("empty assignment accepted")
			}
			continue
		}
		x := start(t, p, in, true)
		d := x.send()
		es := x.expect(d, "evidence-reader", "critical-reader")
		var replies []Response
		claims := []any{}
		for i, stance := range []string{"supports", "challenges"} {
			found := []any{}
			if mask&(1<<i) != 0 {
				found = append(found, Record{"statement": "claim", "source": file, "locator": "page 1", "stance": stance})
				claims = append(claims, found...)
			}
			replies = append(replies, reply(es[i], Record{"claims": found, "gaps": []any{stance}}))
		}
		d = x.send(replies[1], replies[0])
		if len(claims) == 0 {
			x.expect(d)
			if x.s.Outcome != "insufficient" {
				t.Fatal(mask)
			}
			continue
		}
		writer := x.expect(d, "research-writer")[0]
		want := Record{"claims": claims, "gaps": []any{"supports", "challenges"}}
		if canonical(writer.Inputs["evidence"]) != canonical(want) {
			t.Fatal(writer)
		}
		x.expect(x.send(reply(writer, ref("Artifact", "briefing"))))
		if canonical(x.s.Outputs["evidence"]) != canonical(want) {
			t.Fatal(mask)
		}
	}
	x := start(t, p, brief(), false)
	e := x.send().Effects[0]
	x.send(reply(e, Record{"claims": []any{Record{"statement": "claim", "source": ref("Artifact", "forged"), "locator": "p1", "stance": "supports"}}, "gaps": []any{}}))
	if len(x.s.Failures) != 1 {
		t.Fatal("forged source accepted")
	}
}

func TestRefinement(t *testing.T) {
	p := compileFixture(t, spec, catalogue(t))
	for round := 1; round <= 3; round++ {
		for _, choice := range []string{"approve", "reject", "revise"} {
			if choice == "revise" && round < 3 {
				continue
			}
			x := start(t, p, brief(), false)
			d := x.send()
			var previous any
			for i := 1; i <= round; i++ {
				writer := x.expect(d, "specification-writer")[0]
				if canonical(writer.Inputs["previous"]) != canonical(previous) || i > 1 && writer.Inputs["changes"] != "more" {
					t.Fatal(writer)
				}
				previous = ref("Artifact", fmt.Sprint(i))
				gate := x.send(reply(writer, previous)).Effects[0]
				if gate.Kind != "human" || gate.Inputs["candidate"].(Ref).ID != fmt.Sprint(i) {
					t.Fatal(gate)
				}
				x.expect(x.send(x.gate(gate, "revise", "  ")))
				x.expect(x.send(x.gate(gate, "other", "bad")))
				stale := x.gate(gate, "approve", "")
				stale.Result.(Ref).Fields["evidence"] = "other"
				x.expect(x.send(stale))
				if len(x.s.Pending) != 1 {
					t.Fatal("lost gate")
				}
				answer := "revise"
				if i == round {
					answer = choice
				}
				d = x.send(x.gate(gate, answer, "more"))
			}
			x.expect(d)
			want := map[string]string{"approve": "success", "reject": "rejected", "revise": "exhausted"}[choice]
			if x.s.Outcome != want || want == "success" && canonical(x.s.Outputs["spec"]) != canonical(previous) || want != "success" && x.s.Outputs != nil {
				t.Fatal(x.s)
			}
		}
	}
}

var a = Subject{"repo/42", 1, "A"}
var bHead = Subject{"repo/42", 2, "B"}

func facts(sub Subject, names ...string) RecordedInput {
	in := RecordedInput{Subjects: []Subject{sub}}
	registry := SimulationRegistry()
	for _, name := range names {
		name = "ao." + name
		if name == "ao.prOpened" {
			in.Facts = append(in.Facts, Fact{Name: name, Occurrence: "1", Subjects: in.Subjects, Value: testPR(sub.Identity), Check: Check{State: Ready, Reason: "eligible"}})
			continue
		}
		in.Facts = append(in.Facts, Fact{Name: name, Occurrence: "1", Subjects: in.Subjects, Value: ref(registry.Facts[name].Result, sub.Identity+"-"+name), Check: Check{State: Ready, Reason: "eligible"}})
	}
	return in
}
func ack(e Effect) Response { return reply(e, ref("Receipt", e.Key)) }
func (x *simulation) signal(in RecordedInput, name string) Decision {
	x.Helper()
	d := x.step(in)
	if len(d.Signals) != 1 || d.Signals[0].Name != name || !d.Yield {
		x.Fatal(d.Waits, d.Signals, d.Transitions)
	}
	return x.step(RecordedInput{})
}

func TestDesignFirst(t *testing.T) {
	for _, target := range []string{implementation, custom} {
		src := catalogue(t)
		src[design] = strings.ReplaceAll(src[design], implementation, target)
		p := compileFixture(t, design, src)
		if len(p.describe().HumanSteps) == 0 {
			t.Fatal("missing design decision in preview")
		}
		for _, choice := range []string{"reject", "approve", "revise"} {
			x := start(t, p, brief(), true)
			es := x.expect(x.send(), "impact-reader", "test-reader")
			writer := x.expect(x.send(reply(es[1], ref("Artifact", "tests")), reply(es[0], ref("Artifact", "impact"))), "specification-writer")[0]
			if writer.Inputs["files"].([]any)[1].(Ref).ID != "impact" {
				t.Fatal(writer)
			}
			plan := ref("Artifact", "pinned")
			gate := x.send(reply(writer, plan)).Effects[0]
			d := x.send(x.gate(gate, choice, "change"))
			if choice == "revise" {
				for i := range 2 {
					writer = x.expect(d, "specification-writer")[0]
					gate = x.send(reply(writer, ref("Artifact", fmt.Sprint(i)))).Effects[0]
					d = x.send(x.gate(gate, choice, "change"))
				}
			}
			if choice != "approve" {
				x.expect(d)
				if !slices.Contains([]string{"exhausted", "rejected"}, x.s.Outcome) || x.s.Outputs != nil {
					t.Fatal(x.s)
				}
				continue
			}
			lead := x.expect(d, "task.lead")[0]
			if lead.Inputs["plan"].(Ref).ID != plan.ID || len(lead.Inputs["files"].([]any)) != 1 {
				t.Fatal(lead)
			}
			x.expect(x.send(ack(lead)))
			x.expect(x.signal(facts(bHead, "prOpened"), "opened"))
			if target == implementation {
				review := x.expect(x.step(facts(bHead, "reviewBatch")), "ao.requestNativeReview")[0]
				x.expect(x.send(ack(review)))
			} else {
				reserve := x.expect(x.step(facts(bHead, "reviewTarget")), "ao.reserveReview")[0]
				inputs := panelInputs()
				pass := inputs["pr"]
				agents := x.expect(x.send(reply(reserve, pass)), readers...)
				if agents[2].Inputs["spec"].(Ref).ID != plan.ID {
					t.Fatal(agents)
				}
				for _, i := range []int{3, 1, 0} {
					x.expect(x.send(reply(agents[i], review(i, true))))
				}
				submit := x.expect(x.send(reply(agents[2], review(2, false))), "ao.submitReview")[0]
				if submit.Inputs["report"].(Record)["approved"] != false {
					t.Fatal(submit)
				}
				x.expect(x.send(ack(submit)))
				for i := range 2 {
					in := facts(bHead, "feedbackReady")
					in.Facts[0].Occurrence = fmt.Sprint(i)
					feedback := x.expect(x.step(in), "ao.sendFeedback")[0]
					x.expect(x.send(ack(feedback)))
					x.expect(x.step(in))
				}
			}
			x.expect(x.signal(facts(bHead, "readyForHuman"), "ready"))
			if x.s.Outcome != "" {
				t.Fatal("early return")
			}
			x.expect(x.step(facts(bHead, "taskCompleted")))
			if x.s.Outcome != "success" || x.s.Outputs["plan"].(Ref).ID != plan.ID {
				t.Fatal(x.s)
			}
		}
	}
}

func TestImplementationReplay(t *testing.T) {
	src := catalogue(t)
	const copyID = "my.copy@7"
	src[copyID] = strings.ReplaceAll(Implementation, implementation, copyID)
	var golden string
	for _, id := range []string{implementation, copyID} {
		x := start(t, compileFixture(t, id, src), brief(), true)
		lead := x.expect(x.send(), "task.lead")[0]
		x.expect(x.send(ack(lead)))
		x.expect(x.signal(facts(a, "prOpened"), "opened"))
		review := x.expect(x.step(facts(a, "reviewBatch")), "ao.requestNativeReview")[0]
		in := facts(a, "stackConflict", "ciFailure", "mergeEligible")
		ci := x.expect(x.step(in), "ao.sendCI")[0]
		x.expect(x.step(in))
		conflict := x.expect(x.send(ack(ci)), "ao.sendConflict")[0]
		in = facts(a, "feedbackReady")
		in.Responses = []Response{ack(conflict), ack(review)}
		fix := x.expect(x.step(in), "ao.sendFeedback")[0]
		x.expect(x.send(ack(fix)))
		review = x.expect(x.step(facts(bHead, "reviewBatch")), "ao.requestNativeReview")[0]
		x.expect(x.step(facts(a, "mergeEligible", "ciFailure")))
		x.expect(x.send(ack(review)))
		merge := x.expect(x.step(facts(bHead, "mergeEligible")), "ao.merge")[0]
		x.expect(x.send(ack(merge)))
		x.expect(x.step(facts(bHead, "mergeEligible")))
		x.expect(x.signal(facts(bHead, "allMerged"), "merged"))
		complete := x.expect(x.step(facts(bHead, "completionCandidate")), "ao.requestCompletion")[0]
		x.expect(x.send(ack(complete)))
		x.expect(x.step(facts(bHead, "taskCompleted")))
		if x.s.Outcome != "success" {
			t.Fatal(x.s.Outcome)
		}
		trace := strings.Join(x.trace, "\n") + "\n"
		if golden != "" && trace != golden {
			t.Fatal("copy diverged")
		}
		golden = trace
	}
	want, err := os.ReadFile("testdata/implementation.trace")
	if err != nil || golden != string(want) {
		t.Fatalf("unexpected trace:\n%s", golden)
	}
}

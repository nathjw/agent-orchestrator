package workflow

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEndTextContract(t *testing.T) {
	const id = "team.routes@1"
	const prefix = `apiVersion: ao/v1
id: team.routes@1
inputs: {}
outputs: {reason: Text, outcome: Text, guidance: Text}
steps:
  - `
	const output = "end: {reason: yes, outcome: approved, guidance: later}"
	for _, tc := range []struct{ fields, path string }{
		{"end: rejected, guidance: later", "reason"},
		{"end: exhausted, reason: ' '", "reason"},
		{"end: insufficient, reason: 123", "reason"},
		{"end: insufficient, reason: why, guidance: false", "guidance"},
		{"end: rejected, reason: why, guidance: ' '", "guidance"},
		{"end: rejected, reason: [why]", "reason"},
		{"end: rejected, reason: why, action: approve", "action"},
		{"end: rejected, reason: " + strings.Repeat("é", 501), "reason"},
		{"end: rejected, reason: why, guidance: " + strings.Repeat("g", 1001), "guidance"},
		{"end: approved, reason: claims", "end"},
		{output + ", reason: wrong", "reason"},
		{output + ", guidance: wrong", "guidance"},
	} {
		_, err := Compile(id, map[string]string{id: prefix + "{" + tc.fields + "}"}, SimulationRegistry())
		var d Diagnostic
		require.ErrorAs(t, err, &d, tc.fields)
		require.Equal(t, "$.steps.0."+tc.path, d.Path)
	}
	p := compileFixture(t, id, map[string]string{id: prefix + output})
	x := start(t, p, Record{}, true)
	x.expect(x.send())
	require.Equal(t, "success", x.s.Outcome)
	require.Nil(t, x.s.Exit)
	require.Equal(t, Record{"reason": "yes", "outcome": "approved", "guidance": "later"}, x.s.Outputs)
}

func TestNestedEndingOccurrence(t *testing.T) {
	const outer, inner = "team.batch@1", "team.verify@1"
	src := map[string]string{
		outer: `apiVersion: ao/v1
id: team.batch@1
inputs: {question: Text}
outputs: {report: Text}
steps:
  - repeat: 2
    initial: {last: false}
    steps:
      - if: $state.last
        then:
          - id: pass
            transform: {value: $in.question}
          - id: check
            call: team.verify@1
            with: {code: $pass.value}
    next: {last: true}
  - end: insufficient
    reason: Never reached.`,
		inner: `apiVersion: ao/v1
id: team.verify@1
inputs: {code: Text}
outputs: {receipt: Text}
steps:
  - if: {eq: [$in.code, hold]}
    then:
      - end: insufficient
        reason: "Wait for <approval>."
        guidance: "Keep $in.code literal."
  - end: insufficient
    reason: "Wrong ticket."
    guidance: "Check the reference."`,
	}
	p := compileFixture(t, outer, src)
	for _, tc := range []struct{ question, reason, guidance, suffix string }{
		{"hold", "Wait for <approval>.", "Keep $in.code literal.", "0/then/0"},
		{"other", "Wrong ticket.", "Check the reference.", "1"},
	} {
		x := start(t, p, Record{"question": tc.question}, true)
		d := x.send()
		x.expect(d)
		require.Equal(t, "insufficient", x.s.Outcome)
		exit := x.s.Exit
		require.NotNil(t, exit)
		require.Equal(t, inner, exit.Workflow)
		require.Equal(t, tc.reason, exit.Reason)
		require.Equal(t, tc.guidance, exit.Guidance)
		require.Equal(t, "$/0/round/0/then/1/call/"+tc.suffix, exit.Location.Node)
		require.Equal(t, []int{2}, exit.Location.Iterations)
		require.Equal(t, exit, d.Transitions[len(d.Transitions)-1].Exit)
		v := simulateExample(t, []Definition{{Ref: inner, Source: src[inner], Published: true}}, SimulationRequest{Source: src[outer], Prompt: tc.question}, "insufficient")
		require.Equal(t, exit, v.Exit)
		require.Equal(t, exit, v.Steps[len(v.Steps)-1].Exit)
		require.NotContains(t, canonical(v), "Never reached.")
		x.step(RecordedInput{Stop: "cancelled"})
		require.Equal(t, exit, x.s.Exit)
	}
	x := start(t, p, Record{"question": "hold"}, true)
	x.step(RecordedInput{Stop: "cancelled"})
	x.send()
	require.Nil(t, x.s.Exit)
}

func predictions(t *testing.T, x *simulation, gate Effect) *DecisionGuidance {
	t.Helper()
	before := canonical(x.s)
	got := x.p.ExplainDecision(x.s, gate)
	require.NotNil(t, got)
	require.Equal(t, got, x.p.ExplainDecision(x.s, gate))
	require.Equal(t, before, canonical(x.s))
	require.Len(t, got.Choices, len(gate.Choices))
	for i, effect := range got.Choices {
		require.Equal(t, gate.Choices[i], effect.Choice)
	}
	return got
}

func TestDecisionGuidanceProposal(t *testing.T) {
	const id = "lab.proposal@1"
	def := Definition{Ref: id, Source: fixture(t, "proposal"), Published: true}
	launch, err := (Selection{Ref: id, Task: "planning", Harness: "codex"}).Resolve([]Definition{def})
	require.NoError(t, err)
	p, err := Recompile(launch.Graph, launch.Snapshot)
	require.NoError(t, err)
	for _, answer := range []string{"approve", "reject", "revise"} {
		x := start(t, p, brief(), true)
		writer := x.send().Effects[0]
		for i, version := range []string{"v1", "v2", "v3"} {
			pin := ref("Artifact", version)
			gate := x.send(reply(writer, pin)).Effects[0]
			g := predictions(t, x, gate)
			require.True(t, g.Draft)
			require.Equal(t, i+1, g.Round)
			require.Equal(t, 3, g.Limit)
			choice := "revise"
			if i == 2 {
				choice = answer
			}
			d := x.send(x.gate(gate, choice, "feedback"))
			if i < 2 {
				require.Equal(t, "revision", g.Choices[1].Kind)
				require.Equal(t, i+2, g.Choices[1].NextRound)
				writer = x.expect(d, writer.Name)[0]
				require.Equal(t, pin, writer.Inputs["previous"])
				require.Equal(t, "feedback", writer.Inputs["changes"])
			} else if answer == "approve" {
				require.Equal(t, "present", g.Choices[0].Kind)
				require.Equal(t, pin, x.expect(d, "ao.present")[0].Inputs["file"])
			} else {
				x.expect(d)
				effect := g.Choices[1]
				if answer == "reject" {
					effect = g.Choices[2]
				}
				require.Equal(t, "end", effect.Kind)
				require.Equal(t, answer == "revise", effect.FinalRevision)
				require.Equal(t, x.s.Outcome, effect.Outcome)
				require.Equal(t, x.s.Exit.Reason, effect.Reason)
			}
		}
	}
}

func TestDecisionGuidanceExactChoices(t *testing.T) {
	const id = "team.check@1"
	const source = `apiVersion: ao/v1
id: team.check@1
inputs: {ready: Bool}
outputs: {}
steps:
  - repeat: 4
    initial: {}
    steps:
      - id: question
        human: Which route?
        with: {}
        choices: [again, finish, discuss, halt]
      - id: alias
        transform: {route: $question.choice, comment: $question.notes}
      - if: {eq: [finish, $alias.route]}
        then: [{end: {}}]
      - if: {eq: [$alias.route, discuss]}
        then:
          - if: {eq: [$alias.comment, done]}
            then: [{end: {}}]
      - if: {eq: [$alias.route, halt]}
        then:
          - if: $in.ready
            then: [{end: rejected, reason: "Stopped here."}]
    next: {}
  - {id: check, human: Another question, with: {}, choices: [done]}
  - end: {}`
	p := compileFixture(t, id, map[string]string{id: source})
	x := start(t, p, Record{"ready": true}, true)
	gate := x.send().Effects[0]
	for i := 1; i <= 4; i++ {
		g := predictions(t, x, gate)
		require.False(t, g.Draft)
		require.Equal(t, 4, g.Limit)
		require.Equal(t, i, g.Round)
		require.Equal(t, "decision", g.Choices[0].Kind)
		require.Equal(t, "complete", g.Choices[1].Kind)
		require.Equal(t, "unknown", g.Choices[2].Kind)
		require.Equal(t, "end", g.Choices[3].Kind)
		for _, tc := range []struct{ choice, notes, outcome string }{
			{"finish", "", "success"}, {"halt", "", "rejected"}, {"discuss", "done", "success"}, {"discuss", "later", ""},
		} {
			copy := *x
			d := copy.send(copy.gate(gate, tc.choice, tc.notes))
			require.Equal(t, tc.outcome, d.State.Outcome)
			if tc.choice == "halt" {
				require.Equal(t, d.State.Exit.Reason, g.Choices[3].Reason)
			}
		}
		gate = x.send(x.gate(gate, "again", "")).Effects[0]
		require.Equal(t, p.Location(gate.Path).Round, g.Choices[0].NextRound)
	}
	require.Equal(t, "Another question", gate.Name)
	require.Zero(t, predictions(t, x, gate).Round)
	require.Equal(t, "success", x.send(x.gate(gate, "done", "")).State.Outcome)
}

func TestDecisionGuidanceInvocationAndPins(t *testing.T) {
	const id = "team.route@1"
	const source = `apiVersion: ao/v1
id: team.route@1
inputs: {prompt: Text, files: "Artifact[]", other: Artifact}
outputs: {}
steps:
  - repeat: 2
    initial: {}
    steps:
      - id: early
        call: team.specification@1
        with: {prompt: $in.prompt, files: $in.files}
    next: {}
  - id: late
    call: team.specification@1
    with: {prompt: $in.prompt, files: $in.files}
  - id: route
    transform: {selected: $late.spec}
  - if: $ctx.assign
    then:
      - id: send
        agent: task.lead
        session: lead
        prompt: Implement
        with: {brief: $in.prompt, files: $in.files, plan: $route.selected}
        returns: Receipt
  - end: {}`
	for _, tc := range []struct {
		assigned      bool
		binding, want string
	}{
		{true, "$late.spec", "implement"}, {true, "$in.other", "unknown"}, {false, "$late.spec", "complete"},
	} {
		docs := catalogue(t)
		docs[id] = strings.Replace(source, "selected: $late.spec", "selected: "+tc.binding, 1)
		docs[spec] = strings.ReplaceAll(docs[spec], "approve", "release")
		in := brief()
		in["other"] = file
		x := start(t, compileFixture(t, id, docs), in, tc.assigned)
		writer := x.send().Effects[0]
		for i, version := range []string{"outer1", "outer2", "last"} {
			pin := ref("Artifact", version)
			gate := x.send(reply(writer, pin)).Effects[0]
			g := predictions(t, x, gate)
			require.Equal(t, 1, g.Round)
			require.Equal(t, 3, g.Limit)
			require.Equal(t, "release", g.Choices[0].Choice)
			stale := gate
			stale.Evidence = "different"
			require.Nil(t, x.p.ExplainDecision(x.s, stale))
			require.Nil(t, Plan{}.ExplainDecision(x.s, gate))
			d := x.send(x.gate(gate, "release", ""))
			require.Nil(t, x.p.ExplainDecision(x.s, gate))
			if i < 2 {
				require.Equal(t, "agent", g.Choices[0].Kind)
				require.Zero(t, g.Choices[0].NextRound)
				writer = x.expect(d, writer.Name)[0]
				continue
			}
			require.Equal(t, tc.want, g.Choices[0].Kind)
			if !tc.assigned {
				require.Equal(t, "success", d.State.Outcome)
				continue
			}
			lead := x.expect(d, "task.lead")[0]
			require.Equal(t, tc.want == "implement", lead.Inputs["plan"].(Ref).ID == pin.ID)
		}
	}
}

func TestDecisionGuidanceHandler(t *testing.T) {
	docs := catalogue(t)
	docs[watcher] = watching(`{id: check, call: team.specification@1, with: {prompt: $in.prompt, files: $in.files}}`)
	for _, choice := range []string{"reject", "approve"} {
		x := start(t, compileFixture(t, watcher, docs), brief(), false)
		writer := x.step(facts(a, "prOpened")).Effects[0]
		gate := x.send(reply(writer, file)).Effects[0]
		g := predictions(t, x, gate)
		require.Equal(t, "handlerEnd", g.Choices[2].Kind)
		require.Equal(t, "handled", g.Choices[0].Kind)
		d := x.send(x.gate(gate, choice, ""))
		require.Empty(t, d.State.Outcome)
		require.Nil(t, d.State.Exit)
		if choice == "reject" {
			require.Len(t, d.HandlerFailures, 1)
			require.Equal(t, g.Choices[2].Reason, d.State.HandlerExits[d.HandlerFailures[0].Path].Reason)
		} else {
			require.Empty(t, d.HandlerFailures)
		}
	}
}

func TestDecisionGuidanceDifferentOutput(t *testing.T) {
	const review = `  - id: choose
    human: Which file?
    with: {candidate: $report}
    choices: [use]
  - end:`
	source := strings.Replace(twoOutputs, "  - end:", review, 1)
	for _, port := range []string{"briefing", "appendix"} {
		def := Definition{Ref: "team.evidence@2", Published: true, Source: strings.Replace(source, "deliverable: briefing", "deliverable: "+port, 1)}
		launch, err := (Selection{Ref: def.Ref, Task: "planning", Harness: "codex"}).Resolve([]Definition{def})
		require.NoError(t, err)
		p, err := Recompile(launch.Graph, launch.Snapshot)
		require.NoError(t, err)
		x := start(t, p, brief(), true)
		writer := x.send().Effects[0]
		next := x.send(reply(writer, ref("Artifact", "briefing"))).Effects[0]
		gate := x.send(reply(next, ref("Artifact", "appendix"))).Effects[0]
		g := predictions(t, x, gate)
		require.Equal(t, port == "briefing", g.Choices[0].Kind == "present")
		partial := x.s.clone()
		delete(partial.Results, writer.Path)
		require.Equal(t, "unknown", p.ExplainDecision(partial, gate).Choices[0].Kind)
		d := x.send(x.gate(gate, "use", ""))
		require.Equal(t, ref("Artifact", port), x.expect(d, "ao.present")[0].Inputs["file"])
	}
}

func TestDecisionGuidanceHandlerParent(t *testing.T) {
	const gateStep = `{id: check, human: "Proceed?", with: {target: $event}, choices: [continue]}`
	for _, ending := range []bool{false, true} {
		source := watching(gateStep)
		if ending {
			source = strings.NewReplacer("wait: ao.taskCompleted", "wait: ao.prOpened", "end: {result: $done}", "end: rejected\n    reason: The parent stopped.").Replace(source)
		}
		x := start(t, compileFixture(t, watcher, map[string]string{watcher: source}), brief(), false)
		gate := x.step(facts(a, "prOpened")).Effects[0]
		effect := predictions(t, x, gate).Choices[0]
		d := x.send(x.gate(gate, "continue", ""))
		x.expect(d)
		if ending {
			require.Equal(t, "rejected", d.State.Outcome)
			require.Equal(t, ChoiceEffect{Choice: "continue", Kind: "end", Outcome: d.State.Outcome, Reason: d.State.Exit.Reason}, effect)
		} else {
			require.Empty(t, d.State.Outcome)
			require.Equal(t, "handled", effect.Kind)
		}
	}
}

func TestDecisionGuidanceIndependentAlternatives(t *testing.T) {
	source := strings.NewReplacer(
		"previous: $state.previous\n          changes: $state.notes", "previous: $in.seed\n          changes: $in.prompt",
		"with: {candidate: $candidate, previous: $state.previous}", "with: {candidate: $candidate, previous: $state.previous, feedback: $state.notes}",
		"revise", "next",
		"The final draft still needed changes.", "No alternatives remain.",
	).Replace(fixture(t, "proposal"))
	const id = "lab.proposal@1"
	x := start(t, compileFixture(t, id, map[string]string{id: source}), brief(), true)
	writer := x.send().Effects[0]
	for i, version := range []string{"one", "two", "three"} {
		require.Nil(t, writer.Inputs["previous"])
		require.Equal(t, "test", writer.Inputs["changes"])
		gate := x.send(reply(writer, ref("Artifact", version))).Effects[0]
		if i > 0 {
			require.Equal(t, "compare", gate.Inputs["feedback"])
		}
		effect := predictions(t, x, gate).Choices[1]
		d := x.send(x.gate(gate, "next", "compare"))
		if i < 2 {
			require.Equal(t, "agent", effect.Kind)
			writer = x.expect(d, writer.Name)[0]
			continue
		}
		require.Equal(t, "exhausted", d.State.Outcome)
		require.Equal(t, ChoiceEffect{Choice: "next", Kind: "end", Outcome: "exhausted", Reason: d.State.Exit.Reason}, effect)
	}
}

func TestDecisionGuidanceWriterBindings(t *testing.T) {
	const id = "team.loop@1"
	const loop = `apiVersion: ao/v1
id: team.loop@1
inputs: {prompt: Text, files: "Artifact[]", seed: "Artifact?"}
outputs: {}
steps:
  - repeat: 2
    initial: {a: $in.seed, b: ""}
    steps:
      - {id: pass, transform: {last: $state.a, note: $state.b}}
      - id: prepare
        call: team.writer@1
        with: {prompt: $in.prompt, files: $in.files, prior: $pass.last, remarks: $pass.note}
      - {id: review, human: Decide, with: {candidate: $prepare.result}, choices: [next], requireNotes: [next]}
    next: {a: $prepare.result, b: $review.notes}
  - end: exhausted
    reason: No rounds remain.`
	const child = `apiVersion: ao/v1
id: team.writer@1
agents:
  author: {template: ao.specification-writer@1}
inputs: {prompt: Text, files: "Artifact[]", prior: "Artifact?", remarks: Text}
outputs: {result: Artifact}
steps:
  - id: alias
    transform: {notes: $in.remarks, copy: $in.prior}
  - id: authoring
    agent: author
    session: fresh
    prompt: Write
    with: {brief: $in.prompt, files: $in.files, previous: $alias.copy, changes: $alias.notes}
    returns: Artifact
  - end: {result: $authoring}`
	for _, source := range []string{loop, strings.Replace(loop, "$pass.note", "$in.prompt", 1), strings.Replace(loop, "$pass.last", "$in.seed", 1)} {
		x := start(t, compileFixture(t, id, map[string]string{id: source, "team.writer@1": child}), brief(), true)
		writer := x.send().Effects[0]
		first := ref("Artifact", "one")
		gate := x.send(reply(writer, first)).Effects[0]
		effect := predictions(t, x, gate).Choices[0]
		writer = x.send(x.gate(gate, "next", "edit")).Effects[0]
		previous, _ := writer.Inputs["previous"].(Ref)
		revises := previous.ID == first.ID && writer.Inputs["changes"] == "edit"
		require.Equal(t, source == loop, revises)
		require.Equal(t, revises, effect.Kind == "revision")
		gate = x.send(reply(writer, ref("Artifact", "two"))).Effects[0]
		effect = predictions(t, x, gate).Choices[0]
		d := x.send(x.gate(gate, "next", "edit"))
		require.Equal(t, "exhausted", d.State.Outcome)
		require.Equal(t, revises, effect.FinalRevision)
	}
}

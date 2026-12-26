package workflow

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDraftHintRequiresTheActualContinuation(t *testing.T) {
	docs := catalogue(t)
	p := compileFixture(t, design, docs)
	loc := Location{Node: "$/2/call/0/round/1", Round: 2}
	require.Equal(t, "implement", p.DraftDecision(loc, true).Continuation)
	require.Empty(t, p.DraftDecision(loc, false).Continuation)
	docs[spec] = strings.Replace(docs[spec], "changes: $state.notes", "changes: $in.prompt", 1)
	require.Nil(t, compileFixture(t, design, docs).DraftDecision(loc, true))
}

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

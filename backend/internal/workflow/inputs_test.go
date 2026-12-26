package workflow

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkflowInputDescriptors(t *testing.T) {
	const root = "test.inventory@1"
	const source = `apiVersion: ao/v1
id: test.inventory@1
types:
  Item: {id: Int}
inputs:
  items: {type: "Item[]", minItems: 2}
  mode: {enum: [fast, full]}
  note: Text?
outputs: {rows: "Item[]"}
steps:
 - end: {rows: $in.items}`
	for _, tc := range []struct{ expr, path string }{
		{"{typo: Text}", ".typo"}, {"{type: Text, nonblank: true}", ".nonblank"},
		{"{type: Int, nonBlank: true}", ".nonBlank"}, {"{type: Text, nonBlank: false}", ".nonBlank"},
		{"{type: Text, nonBlank: 1}", ".nonBlank"}, {"{type: Text, minItems: 1}", ".minItems"},
		{"{type: 'Text[]?', minItems: 1}", ".type"}, {"{type: 'Text?', nonBlank: true}", ".type"},
		{"{type: 'Item[]', minItems: -1}", ".minItems"}, {"{type: 'Int[]', minItems: 1.5}", ".minItems"},
		{"{type: 'Int[]', minItems: '2'}", ".minItems"}, {"{type: 'Int[]', minItems: 33}", ".minItems"},
		{"{type: 'Artifact[]', minItems: 9}", ".minItems"}, {"{type: Unknown}", ".type"},
		{"{type: [Text]}", ".type"}, {"{nonBlank: true}", ".type"}, {"[Text]", ""},
	} {
		_, err := Compile(root, map[string]string{root: strings.Replace(source, `{type: "Item[]", minItems: 2}`, tc.expr, 1)}, SimulationRegistry())
		var d Diagnostic
		require.ErrorAs(t, err, &d, tc.expr)
		require.Equal(t, "$.inputs.items"+tc.path, d.Path, tc.expr)
	}
	plan := compileFixture(t, root, map[string]string{root: source})
	ctx := Record{"assign": true}
	_, err := Start(plan, "run", Record{"mode": "fast"}, ctx, 0)
	var issues InputIssues
	require.ErrorAs(t, err, &issues)
	require.Equal(t, "$.inputs.items", issues[0].Path)
	require.Equal(t, "required", issues[0].Code)
	for _, bad := range []any{nil, []any{}, []any{Record{"id": 1}}, []any{Record{"id": 1}, Record{"id": "2"}}, "two"} {
		_, err := Start(plan, "run", Record{"items": bad, "mode": "fast"}, ctx, 0)
		require.ErrorAs(t, err, &issues)
		require.ErrorContains(t, err, "$.inputs.items")
	}
	items := []any{Record{"id": 1}, Record{"id": 2}}
	run := start(t, plan, Record{"items": items, "mode": "fast"}, true)
	run.expect(run.send())
	require.Equal(t, items, run.s.Outputs["rows"])
}

func TestWorkflowTaskInputsIndependentOfGraph(t *testing.T) {
	const id = "team.inventory@4"
	source := strings.NewReplacer(research, id, "files:", "receipts:", "$in.files", "$in.receipts", "minItems: 1", "minItems: 2", "steps:\n", `steps:
  - id: description
    transform: {question: $in.prompt}
  - if: {empty: $in.receipts}
    then: [{end: rejected}]
`).Replace(fixture(t, "research"))
	def := Definition{Ref: id, Source: source, Published: true}
	docs := append(Builtins(), def)
	entry, _, err := CatalogueEntry(def, docs)
	require.NoError(t, err)
	require.Equal(t, "planning", entry.TaskType)
	require.Equal(t, 2, *entry.Requirements["receipts"].MinItems)
	for _, queued := range []bool{false, true} {
		s := Selection{Task: "planning", Ref: id, Harness: "codex", Assign: true, Queued: queued, Prompt: "compare"}
		for _, count := range []int{0, 1, 2, 1, 0} {
			s.FileCount = count
			launch, err := s.Resolve(docs)
			if count < 2 {
				var issues InputIssues
				require.ErrorAs(t, err, &issues)
				require.Equal(t, "$.inputs.receipts", issues[0].Path)
				require.Equal(t, count, *issues[0].Actual)
				require.Equal(t, 2, *issues[0].Minimum)
				continue
			}
			require.NoError(t, err)
			p, err := Recompile(launch.Graph, launch.Snapshot)
			require.NoError(t, err)
			files := []any{ref("Artifact", "a"), ref("Artifact", "b")}
			bad := p.TaskInputs("  \t\n", files)
			_, err = Start(p, "blank", bad, Record{"assign": true}, 0)
			require.ErrorContains(t, err, "$.inputs.prompt")
			_, err = Start(p, "empty", p.TaskInputs("compare", []any{}), Record{"assign": true}, 0)
			require.ErrorContains(t, err, "$.inputs.receipts")
			run := start(t, p, p.TaskInputs("compare", files), true)
			for _, e := range run.expect(run.send(), "evidence-reader", "critical-reader") {
				require.Equal(t, files, e.Inputs["sources"])
			}
		}
		s.Fork = true
		_, err = s.Resolve(docs)
		require.ErrorContains(t, err, "$.inputs.receipts")
		s.Assign = false
		_, err = s.Resolve(docs)
		require.NoError(t, err)
	}
	shorthand := strings.Replace(source, `{type: "Artifact[]", minItems: 2}`, `"Artifact[]"`, 1)
	p := compileFixture(t, id, map[string]string{id: shorthand})
	require.Nil(t, p.root.requirements["receipts"].MinItems)
	run := start(t, p, p.TaskInputs("compare", []any{}), true)
	run.expect(run.send())
	require.Equal(t, "rejected", run.s.Outcome)
	require.Nil(t, p.ExplainExit(run.s))
}

func TestWorkflowChildChecksComputedInputsOnEntry(t *testing.T) {
	const parent = "team.caller@1"
	src := catalogue(t)
	base := `apiVersion: ao/v1
id: team.caller@1
inputs: {query: {type: Text, nonBlank: true}, records: "Artifact[]", read: Bool}
outputs: {}
steps:
  - id: copy
    transform: {received: $in.records}
%s
  - end: {}`
	src[parent] = fmt.Sprintf(base, `  - call: team.research@1
    id: child
    with: {prompt: $in.query, files: $copy.received}`)
	_, err := Compile(parent, src, SimulationRegistry())
	require.ErrorContains(t, err, "inputs.records")
	src[parent] = fmt.Sprintf(base, `  - if: $in.read
    then:
      - call: team.research@1
        id: child
        with: {prompt: $in.query, files: {concat: [$copy.received, $in.records]}}`)
	p := compileFixture(t, parent, src)
	for _, read := range []bool{true, false} {
		x := start(t, p, Record{"query": "compare", "records": []any{}, "read": read}, true)
		d := x.send()
		require.Empty(t, d.Effects)
		require.Len(t, x.s.Frames, 1)
		if read {
			require.Contains(t, fmt.Sprint(x.s.Failures), "Add 1 more file")
		} else {
			require.Equal(t, "success", x.s.Outcome)
		}
	}
}

func TestWorkflowOptionalShorthand(t *testing.T) {
	const id = "team.optional@1"
	const source = `apiVersion: ao/v1
id: team.optional@1
inputs: {question: "Text?", documents: "Artifact[]?"}
outputs: {result: Artifact}
steps:
  - end: rejected`
	p := compileFixture(t, id, map[string]string{id: source})
	require.Equal(t, "planning", p.binding())
	for _, inputs := range []Record{{}, p.TaskInputs("compare", []any{})} {
		_, err := Start(p, "run", inputs, Record{"assign": true}, 0)
		require.NoError(t, err)
	}
}

func TestWorkflowUnassignedInputBoundaries(t *testing.T) {
	src := catalogue(t)
	src[design] = strings.Replace(src[design], `inputs: {prompt: Text, files: "Artifact[]"}`, `inputs: {prompt: {type: Text, nonBlank: true}, files: {type: "Artifact[]", minItems: 1}}`, 1)
	p := compileFixture(t, design, src)
	for _, in := range []Record{p.TaskInputs("", []any{}), p.TaskInputs("question", []any{}), p.TaskInputs("   ", []any{file})} {
		x := start(t, p, in, false)
		for range 2 {
			d := x.send()
			x.expect(d)
			require.Empty(t, d.State.Pending)
			require.Contains(t, fmt.Sprint(d.State.Failures), "$.inputs.")
		}
	}
	wrapped, err := build(Definition{Ref: research, Source: src[research]}, Builtins(), Role{Harness: "task"}, false, false, "planning")
	require.NoError(t, err)
	x := start(t, wrapped, wrapped.TaskInputs("", []any{}), false)
	d := x.send()
	x.expect(d)
	require.Empty(t, d.State.Failures)
	require.Contains(t, fmt.Sprint(d.Waits), "ao.taskCompleted")
	require.False(t, d.Obligations)
}

func TestWorkflowMandatoryCallGuarantees(t *testing.T) {
	const parent = "team.caller@1"
	const child = "team.notes@1"
	const caller = `apiVersion: ao/v1
id: team.caller@1
types:
  Note: {note: Text}
agents:
  reader: {harness: codex, model: default, effort: default, instructions: Read, inputs: {}, returns: Note}
inputs: {records: "Artifact[]"}
outputs: {}
steps:
%s
  - end: {}`
	const parallel = `  - id: group
    parallel:
      - {id: sibling, agent: reader, session: fresh, prompt: Read, with: {}, returns: Note}
      - {id: child, call: team.notes@1, with: {files: $in.records}}
    join: all`
	const repeat = `  - repeat: 2
    initial: {}
    steps:
      - id: copy
        transform: {received: $in.records}
      - {id: child, call: team.notes@1, with: {files: $copy.received}}
    next: {}`
	src := map[string]string{child: `apiVersion: ao/v1
id: team.notes@1
inputs: {files: {type: "Artifact[]", minItems: 1}}
outputs: {note: Text}
steps:
  - end: {note: done}`}
	for _, tc := range []struct{ steps, path string }{
		{parallel, "$.steps.0.parallel.1.with.files"},
		{repeat, "$.steps.0.steps.1.with.files"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			src[parent] = fmt.Sprintf(caller, tc.steps)
			_, err := Compile(parent, src, SimulationRegistry())
			var diagnostic Diagnostic
			require.ErrorAs(t, err, &diagnostic)
			require.Equal(t, "input_guarantee", diagnostic.Reason)
			require.Equal(t, tc.path, diagnostic.Path)
			require.Contains(t, diagnostic.Problem, "inputs.records")
			src[parent] = strings.Replace(src[parent], `records: "Artifact[]"`, `records: {type: "Artifact[]", minItems: 1}`, 1)
			p := compileFixture(t, parent, src)
			_, err = Start(p, "run", Record{"records": []any{}}, Record{"assign": true}, 0)
			require.ErrorContains(t, err, "$.inputs.records")
		})
	}
	src[parent] = fmt.Sprintf(caller, `  - if: $ctx.assign
    then:
      - {id: child, call: team.notes@1, with: {files: $in.records}}`)
	p := compileFixture(t, parent, src)
	for _, assigned := range []bool{false, true} {
		x := start(t, p, Record{"records": []any{}}, assigned)
		x.expect(x.send())
		if assigned {
			require.Contains(t, x.s.Failures["$/0/then/0"], "Add 1 more file")
		} else {
			require.Equal(t, "success", x.s.Outcome)
		}
	}
}

package workflow

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const twoOutputs = `apiVersion: ao/v1
id: team.evidence@2
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {briefing: Artifact, appendix: Artifact}
deliverable: briefing
agents:
  writer: {template: ao.impact-reader@1}
steps:
  - {id: report, agent: writer, session: fresh, prompt: Report, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - {id: sources, agent: writer, session: fresh, prompt: Sources, with: {brief: $in.prompt, files: $in.files}, returns: Artifact}
  - if: {eq: [$in.prompt, stop]}
    then: [{end: insufficient}]
  - end: {briefing: $report, appendix: $sources}`

func TestWorkflowDeliverable(t *testing.T) {
	def := Definition{Ref: "team.evidence@2", Published: true, Source: twoOutputs}
	for _, name := range []string{"missing", "Briefing", "briefing.title", "$report", "' briefing'", "true", "[]", "{key: briefing}", "''"} {
		bad := def
		bad.Source = strings.Replace(twoOutputs, "deliverable: briefing", "deliverable: "+name, 1)
		_, err := InspectDefinition(bad, nil, "")
		var diag Diagnostic
		require.ErrorAs(t, err, &diag)
		require.Equal(t, "$.deliverable", diag.Path)
	}
	for _, typ := range []string{"Artifact?", "Artifact[]", "Text", "Receipt", "MergeProof", "Decision", "Int", "Settlement"} {
		bad := def
		bad.Source = strings.Replace(twoOutputs, "briefing: Artifact", "briefing: '"+typ+"'", 1)
		_, err := InspectDefinition(bad, nil, "")
		require.ErrorContains(t, err, "$.deliverable")
	}
	for _, tc := range []struct{ old, next, path string }{
		{"then: [{end: insufficient}]", "then: [{end: {briefing: $report}}]", "then.0.end.appendix"},
		{"appendix: $sources", "appendix: literal", "end.appendix"},
		{"appendix: $sources", "appendix: $missing", "end.appendix"},
		{"  - end:", "  - action: ao.present\n    with: {file: $sources}\n  - end:", ".action"},
	} {
		bad := def
		bad.Source = strings.Replace(twoOutputs, tc.old, tc.next, 1)
		_, err := InspectDefinition(bad, nil, "")
		require.ErrorContains(t, err, tc.path)
	}
	unselected := def
	unselected.Source = strings.Replace(twoOutputs, "deliverable: briefing", "", 1)
	unselected.Deliverable = "appendix"
	entry, _, err := CatalogueEntry(unselected, nil)
	require.NoError(t, err)
	require.True(t, entry.NeedsDeliverable)
	require.Empty(t, entry.TaskType)
	require.Empty(t, entry.Deliverable)
	for _, queued := range []bool{false, true} {
		selectTask := Selection{Ref: def.Ref, Task: "planning", Harness: "codex", Queued: queued}
		launch, err := selectTask.Resolve([]Definition{unselected})
		require.ErrorContains(t, err, "Choose the file to present")
		require.Empty(t, launch.Graph)
		launch, err = selectTask.Resolve([]Definition{def})
		require.NoError(t, err)
		plan, err := Recompile(launch.Graph, launch.Snapshot)
		require.NoError(t, err)
		require.Equal(t, "briefing", plan.PresentationPort())
		// An already resolved alphabetical wrapper must not be re-admitted.
		old := plan.snapshot
		child, err := Import(old.Sources["ao.output@1"])
		require.NoError(t, err)
		delete(child.Fields, "deliverable")
		old.Sources["ao.output@1"] = child.Canonical()
		old.Sources[old.Root] = strings.Replace(old.Sources[old.Root], "$output.briefing", "$output.appendix", 1)
		_, err = PinnedImplementation(canonical(old), digest(old), def.Ref, queued, false)
		require.ErrorContains(t, err, "Choose the file")
		for _, prompt := range []string{"go", "stop"} {
			run := start(t, plan, plan.TaskInputs(prompt, []any{}), true)
			report := run.expect(run.send(), "writer")[0]
			sources := run.expect(run.send(reply(report, ref("Artifact", "report-v3"))), "writer")[0]
			next := run.send(reply(sources, ref("Artifact", "sources-v1")))
			if prompt == "stop" {
				run.expect(next)
				require.Equal(t, "insufficient", next.State.Outcome)
				continue
			}
			present := run.expect(next, "ao.present")[0]
			require.Equal(t, Record{"file": ref("Artifact", "report-v3")}, present.Inputs)
			run.expect(run.send(reply(present, ref("Receipt", present.Key))))
			run.expect(run.send())
		}
	}
	single := unselected
	single.Source = strings.NewReplacer(", appendix: Artifact", "", ", appendix: $sources", "").Replace(single.Source)
	entry, _, err = CatalogueEntry(single, nil)
	require.NoError(t, err)
	require.Equal(t, "briefing", entry.Deliverable)
	require.Equal(t, "planning", entry.TaskType)
	single.Source = strings.NewReplacer("briefing: Artifact", "answer: Text", "briefing: $report", "answer: $in.prompt").Replace(single.Source)
	entry, _, err = CatalogueEntry(single, nil)
	require.NoError(t, err)
	require.Empty(t, entry.TaskType)
	require.Empty(t, entry.Deliverable)
	trace, err := Simulate(t.Context(), "scratch", nil, SimulationRequest{Source: twoOutputs, Prompt: "go", Scenario: filesExample})
	require.NoError(t, err)
	require.Equal(t, "briefing", trace.Deliverable)
	require.Equal(t, "success", trace.Status)
	for _, step := range trace.Steps {
		require.NotContains(t, step.Detail, "ao.present")
	}
}

func TestWorkflowNamedCaller(t *testing.T) {
	const caller = `apiVersion: ao/v1
id: team.caller@1
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {chosen: Artifact}
steps:
 - {id: research, call: team.evidence@2, with: {prompt: $in.prompt, files: $in.files}}
 - end: {chosen: $research.appendix}`
	parent := Definition{Ref: "team.caller@1", Source: caller, Published: true}
	for _, choice := range []string{"deliverable: briefing", "deliverable: appendix", ""} {
		child := Definition{Ref: "team.evidence@2", Source: strings.Replace(twoOutputs, "deliverable: briefing", choice, 1), Published: true, Family: &Family{Archived: true, Name: "Same"}}
		docs := []Definition{child, parent}
		plan, err := build(parent, docs, Role{Harness: "task", Model: "saved"}, false, false, "planning")
		require.NoError(t, err)
		x := start(t, plan, plan.TaskInputs("question", []any{}), true)
		report := x.expect(x.send(), "writer")[0]
		sources := x.expect(x.send(reply(report, ref("Artifact", "report-v3"))), "writer")[0]
		present := x.expect(x.send(reply(sources, ref("Artifact", "sources-v1"))), "ao.present")[0]
		require.Equal(t, ref("Artifact", "sources-v1"), present.Inputs["file"])
		docs[0].Source = strings.ReplaceAll(child.Source, "appendix", "other")
		_, err = InspectDefinition(parent, docs, "")
		require.ErrorContains(t, err, "$.steps.1.end.chosen")
		docs[0].Ref = "team.evidence@3"
		_, err = InspectDefinition(parent, docs, "")
		require.ErrorContains(t, err, "$.steps.0.call")
	}
}

func TestWorkflowNamedRecordChecks(t *testing.T) {
	const child = `apiVersion: ao/v1
id: team.classify@1
types: {Status: {approved: Bool, detail: Text}}
validate: {Status: $value.approved}
inputs: {status: Status}
outputs: {result: Status}
steps:
  - end: {result: $in.status}`
	const parent = `apiVersion: ao/v1
id: team.parent@1
types: {Assessment: {approved: Bool, detail: Text}}
validate: {Assessment: $value.approved}
inputs: {status: Assessment}
outputs: {report: Assessment, text: Text}
steps:
  - {id: review, call: team.classify@1, with: {status: $in.status}}
  - {id: summary, transform: {data: $review.result}}
  - end: {report: $summary.data, text: $review.result.detail}`
	const id = "team.parent@1"
	docs := map[string]string{id: parent, "team.classify@1": child}
	p := compileFixture(t, id, docs)
	status := Record{"approved": true, "detail": "ready"}
	x := start(t, p, Record{"status": status}, false)
	done := x.send()
	require.Equal(t, "success", done.State.Outcome)
	for _, value := range []any{Record{"approved": false, "detail": "invalid"}, "string", ref("Artifact", "invented")} {
		x = start(t, p, Record{"status": status}, false)
		x.s.Results["$/0"] = Record{"result": value}
		invalid := x.send()
		require.Empty(t, invalid.State.Outcome)
		require.NotEmpty(t, invalid.State.Failures["$/0"])
		require.Empty(t, invalid.Effects)
	}
	for _, replacement := range []string{"", "validate: {Assessment: {eq: [$value.approved, false]}}"} {
		docs[id] = strings.Replace(parent, "validate: {Assessment: $value.approved}", replacement, 1)
		_, err := Compile(id, docs, SimulationRegistry())
		require.ErrorContains(t, err, "$.steps.0.with.status")
	}
	docs[id] = parent
	docs["team.classify@1"] = strings.Replace(child, "result: Status", "result: 'Status?'", 1)
	_, err := Compile(id, docs, SimulationRegistry())
	require.ErrorContains(t, err, "$.steps.2.end.report")
}

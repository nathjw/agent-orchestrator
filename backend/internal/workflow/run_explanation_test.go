package workflow

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExitRequiresPinnedInputAndBranch(t *testing.T) {
	docs := catalogue(t)
	plan := compileFixture(t, research, docs)
	require.True(t, plan.RequiresSourceFiles())
	state := RunState{Plan: plan.hash, Outcome: "insufficient"}
	require.Nil(t, plan.ExplainExit(state))
	state.Frames = map[string]Record{"$": {"files": []any{}}}
	require.Equal(t, "empty_files", plan.ExplainExit(state).Kind)
	state.Frames["$"]["files"] = []any{Ref{Kind: "Artifact", ID: "one"}}
	require.Nil(t, plan.ExplainExit(state))

	// A different guard can return exactly the same outcome without checking files.
	docs[spec] = strings.Replace(docs[spec], "end: exhausted", "end: insufficient", 1)
	other := compileFixture(t, spec, docs)
	require.False(t, other.RequiresSourceFiles())
	state.Plan = other.hash
	state.Frames["$"]["files"] = []any{}
	require.Nil(t, other.ExplainExit(state))
	require.Nil(t, plan.ExplainExit(state))
}

func TestDraftHintRequiresTheActualContinuation(t *testing.T) {
	docs := catalogue(t)
	p := compileFixture(t, design, docs)
	loc := Location{Node: "$/2/call/0/round/1", Round: 2}
	require.Equal(t, "implement", p.DraftDecision(loc, true).Continuation)
	require.Empty(t, p.DraftDecision(loc, false).Continuation)
	docs[spec] = strings.Replace(docs[spec], "changes: $state.notes", "changes: $in.prompt", 1)
	require.Nil(t, compileFixture(t, design, docs).DraftDecision(loc, true))
}

func TestWorkflowFileGuardFollowsOnlyEntryEvidence(t *testing.T) {
	src := catalogue(t)
	const root = "team.question@3"
	src[root] = `apiVersion: ao/v1
id: team.question@3
inputs: {prompt: Text, files: "Artifact[]"}
outputs: {briefing: Artifact}
steps:
  - id: read
    call: team.research@1
    with: {prompt: $in.prompt, source: $in.files}
  - end: {briefing: $read.briefing}`
	src[research] = strings.NewReplacer("files:", "source:", "$in.files", "$in.source").Replace(src[research])
	p := compileFixture(t, root, src)
	require.True(t, p.RequiresSourceFiles())
	require.ErrorIs(t, p.CheckAssignment(false), ErrSourceFiles)
	require.NoError(t, p.CheckAssignment(true))
	x := start(t, p, Record{"prompt": "question", "files": []any{}}, true)
	x.expect(x.send())
	require.Equal(t, "insufficient", x.s.Outcome)
	require.Equal(t, "empty_files", p.ExplainExit(x.s).Kind)
	src[research] = strings.Replace(src[research], "  - if: {empty: $in.source}\n    then:\n      - end: insufficient\n", "", 1)
	other := compileFixture(t, root, src)
	require.False(t, other.RequiresSourceFiles())
	y := start(t, other, Record{"prompt": "question", "files": []any{}}, true)
	y.expect(y.send(), "evidence-reader", "critical-reader")
}

func TestWorkflowFileGuardBeforePlanningWatch(t *testing.T) {
	const id = "team.file-plan@2"
	parent := strings.Replace(template("planning.yaml"), "ao.planning@1", id, 1)
	source := strings.Replace(parent, "  - if: $ctx.assign", "  - if: {empty: $in.files}\n    then: [{end: insufficient}]\n  - if: $ctx.assign", 1)
	doc := Definition{Ref: id, Source: source, Published: true}
	docs := append(Builtins(), doc)
	p, err := build(doc, docs, Role{Harness: "codex", Model: "default"}, false, false, "planning")
	require.NoError(t, err)
	x := start(t, p, Record{"prompt": "Question", "files": []any{}}, true)
	x.expect(x.send())
	require.Equal(t, "insufficient", x.s.Outcome)
	preview, _, err := CatalogueEntry(doc, docs)
	require.NoError(t, err)
	require.Equal(t, "planning", preview.TaskType)
	require.True(t, preview.RequiresSourceFiles)
	require.Equal(t, "empty_files", p.ExplainExit(x.s).Kind)
	for _, queued := range []bool{false, true} {
		selection := Selection{Ref: id, Task: "planning", Harness: "codex", Assign: true, Queued: queued}
		_, err = selection.Resolve(docs)
		require.ErrorIs(t, err, ErrSourceFiles)
		selection.HasFiles = true
		_, err = selection.Resolve(docs)
		require.NoError(t, err)
	}
	doc.Source = parent
	unchanged, _, err := CatalogueEntry(doc, docs)
	require.NoError(t, err)
	require.False(t, unchanged.RequiresSourceFiles)
}

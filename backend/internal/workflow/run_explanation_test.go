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

func TestWorkflowPublishedResearchExit(t *testing.T) {
	def := Definition{Ref: research, Source: fixture(t, "research-before-inputs"), Published: true}
	launch, err := (Selection{Ref: research, Task: "planning", Harness: "codex", Assign: true, Prompt: "question", FileCount: 1}).Resolve(append(Builtins(), def))
	require.NoError(t, err)
	p, err := Recompile(launch.Graph, launch.Snapshot)
	require.NoError(t, err)
	x := start(t, p, p.TaskInputs("question", []any{file}), true)
	readers := x.expect(x.send(), "evidence-reader", "critical-reader")
	empty := Record{"claims": []any{}, "gaps": []any{}}
	x.expect(x.send(reply(readers[0], empty), reply(readers[1], empty)))
	require.Equal(t, "insufficient", x.s.Outcome)
	exit := p.ExplainExit(x.s)
	require.NotNil(t, exit)
	require.Equal(t, "$/0/then/0/call/3", exit.Condition)
	require.Equal(t, "empty_findings", exit.Kind)
	unread := start(t, p, p.TaskInputs("question", []any{}), true)
	unread.expect(unread.send())
	require.Nil(t, p.ExplainExit(unread.s))
}

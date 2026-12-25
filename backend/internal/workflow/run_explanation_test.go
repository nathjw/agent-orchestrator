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

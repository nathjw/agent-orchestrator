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

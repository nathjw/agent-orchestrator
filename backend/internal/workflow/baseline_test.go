package workflow

import (
	"os"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Captured with ResolveImplementation on 1f4fd9825e, before registry pruning.
// Do not regenerate this envelope with the current compiler.
func TestPreAgentsQueuedImplementation(t *testing.T) {
	raw, e := os.ReadFile("testdata/pre-agents.json")
	if e != nil {
		t.Fatal(e)
	}
	const approved = "09faa175386da785985b7c8bc23c0438737fa44f111805800593fc29b6e96790"
	p, e := PinnedImplementation(string(raw), approved, domain.ImplementationWorkflow, true, false)
	if e != nil || p.Digest() != approved || p.Role("impact-reader").Version != 1 {
		t.Fatal(e)
	}
	x := start(t, p, brief(), true)
	x.expect(x.send(), "task.lead")
}

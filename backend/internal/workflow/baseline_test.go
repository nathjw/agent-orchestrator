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
	if len(p.Readers()) != 0 || p.PanelRole("impact-reader").Version != 0 || p.EffectRole(Effect{Name: "impact-reader"}).Version != 0 {
		t.Fatal("unused registry entry became executable")
	}
	if _, err := p.WithAgents(map[string]TaskAgentSettings{"impact-reader": {}}, domain.WorkflowPublisher{}); err == nil {
		t.Fatal("accepted a binding for an unused agent")
	}
	fresh, err := ResolveImplementation(domain.ImplementationWorkflow, "codex", "default", "default", "", true, false)
	if err != nil {
		t.Fatal(err)
	}
	current, err := PinnedImplementation(fresh.Graph, fresh.Snapshot, domain.ImplementationWorkflow, true, false)
	if err != nil || len(current.snapshot.Registry.Roles) != 1 || current.Role("task.lead").Version != 1 || len(current.snapshot.Registry.Templates) > 0 {
		t.Fatal("unexpected native bindings", err)
	}
	x := start(t, p, brief(), true)
	x.expect(x.send(), "task.lead")
}

func BenchmarkHostPlan(b *testing.B) {
	launch, err := ResolveImplementation(domain.ImplementationWorkflow, "codex", "default", "default", "", false, false)
	if err != nil {
		b.Fatal(err)
	}
	var plans InspectionPlans
	for b.Loop() {
		if _, err := plans.LoadPinned(launch.Graph, launch.Snapshot, domain.ImplementationWorkflow); err != nil {
			b.Fatal(err)
		}
	}
}

func TestHostPlanRechecksBytesAndReference(t *testing.T) {
	launch, err := ResolveImplementation(domain.ImplementationWorkflow, "codex", "default", "default", "", false, false)
	if err != nil {
		t.Fatal(err)
	}
	var plans InspectionPlans
	if _, err := plans.LoadPinned(launch.Graph, launch.Snapshot, domain.ImplementationWorkflow); err != nil {
		t.Fatal(err)
	}
	if _, err := plans.LoadPinned(launch.Graph, launch.Snapshot, "wrong"); err == nil {
		t.Fatal("wrong reference accepted")
	}
	if _, err := plans.LoadPinned("{}", launch.Snapshot, domain.ImplementationWorkflow); err == nil {
		t.Fatal("changed graph accepted")
	}
	if _, err := plans.LoadPinned(launch.Graph, "different", domain.ImplementationWorkflow); err == nil {
		t.Fatal("changed approval accepted")
	}
}

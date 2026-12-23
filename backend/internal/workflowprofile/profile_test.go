package workflowprofile

import (
	"strings"
	"testing"

	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestReaderProfileCompatibilityAndPreview(t *testing.T) {
	r := flow.Role{Session: "fresh", Context: "selected", Tools: "read-only", Isolated: true, Harness: "claude-code", Model: "default", Effort: "default"}
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_PORT", "9876")
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE", "")
	old := flow.Identity(r.Harness, "9876")
	r.Profile = old
	if p, err := Resolve(t.Context(), r); err != nil || p.ID != old || p.Claude != nil {
		t.Fatal(err)
	}
	r.Tools = "checkout"
	if _, err := Resolve(t.Context(), r); err == nil {
		t.Fatal("elevated tools admitted")
	}
	r.Tools = "read-only"
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_NATIVE", "1")
	if _, err := Resolve(t.Context(), r); err == nil {
		t.Fatal("ambiguous profile")
	}
	t.Setenv("AO_WORKFLOW_CLAUDE_CODE_PORT", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	if _, err := Resolve(t.Context(), r); err == nil {
		t.Fatal("missing account")
	}
	v := flow.Preview{Readers: []flow.Preset{{Role: "reader", Harness: r.Harness, Model: r.Model, Effort: r.Effort}}}
	Preview(t.Context(), &v)
	if len(v.Bindings) != 1 || !strings.Contains(v.Bindings[0], "Unavailable") {
		t.Fatal(v)
	}
}

package cli

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/renderpage"
)

func TestRenderHelpAndNativeSchemaShareLimits(t *testing.T) {
	help, _, err := executeCLI(t, Deps{}, "render", "--help")
	if err != nil {
		t.Fatal(err)
	}
	tools := runMCP(t, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)[0].Result.Tools
	schema := tools[1].InputSchema.Properties
	if schema["html"]["maxLength"] != float64(renderpage.MaxSourceBytes) {
		t.Fatal(schema["html"])
	}
	if schema["height"]["minimum"] != float64(80) || schema["height"]["maximum"] != float64(2000) {
		t.Fatal(schema["height"])
	}
	for _, text := range []string{help, mcpTools[1]["description"].(string)} {
		for _, want := range []string{"5,242,880 UTF-8 bytes", "25 MiB", "10 MiB", "panel_only", "fullscreen"} {
			if !strings.Contains(text, want) {
				t.Errorf("missing contract detail %q", want)
			}
		}
	}
	if schema["height"]["description"] != renderHeightGuide || !strings.Contains(help, renderHeightGuide) {
		t.Fatal("height guidance differs")
	}
}

func TestArtifactHelpExposesPresentationAndResultFlags(t *testing.T) {
	help, _, err := executeCLI(t, Deps{}, "artifact", "add", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--show", "--title", "--request-id", "--json", "--primary", "--support", "--results-file"} {
		if !strings.Contains(help, flag) {
			t.Errorf("missing flag %s", flag)
		}
	}
	schema := mcpTools[0]["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	for _, name := range []string{"paths", "title", "requestId", "results"} {
		if props[name] == nil {
			t.Errorf("missing native input %s", name)
		}
	}
}

func TestPresentationSummaryPreservesPartialOutcome(t *testing.T) {
	href := "ao://sessions/demo%20project/child%202/artifacts/evidence/Before%20%231%3F.png"
	for _, state := range []string{"inline", "panel_only", "unsupported"} {
		got := artifactAddSummary(artifactRegisterResponse{
			Registered: []string{"evidence/Before #1?.png"}, RequestID: "retry-1", Partial: state != "inline",
			Artifacts: []domain.ArtifactReference{{Href: href, Registered: true, Presentation: state, Reason: "test_reason"}},
			Results:   []domain.PlanningReference{{Kind: "artifact", Reference: "evidence/Before #1?.png"}},
		})
		for _, want := range []string{href + ": " + state, "test_reason", "retry-1", "Recorded 1 primary result", "workflow state unchanged"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %q in %q", state, want, got)
			}
		}
		if strings.Contains(got, "Presentation incomplete") != (state != "inline") {
			t.Fatal(got)
		}
	}
}

func TestResultOnlySummaryKeepsCanonicalChildOwnerAndVersion(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "parent")
	got := artifactAddSummary(artifactRegisterResponse{Results: []domain.PlanningReference{{
		Kind: "artifact", ProjectID: "demo project", SessionID: "child 2", Reference: "evidence/Before #1?.png", Version: 3,
		Supporting: []domain.PlanningReference{{Kind: "artifact", SessionID: "standalone", Reference: "plan.md"}},
	}}})
	for _, want := range []string{"ao://sessions/demo%20project/child%202/artifacts/evidence/Before%20%231%3F.png", "evidence version 3; link opens latest", "ao://sessions/__standalone__/standalone/artifacts/plan.md", "result area"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "/parent/") {
		t.Fatal(got)
	}
}

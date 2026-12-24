package workflow

import (
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const architect = "team.architecture@1"
const assessments = "team.assessments@1"

func TestFreshRoleContracts(t *testing.T) {
	docs := []Definition{{Ref: architect, Source: fixture(t, "architecture"), Published: true}, {Ref: assessments, Source: fixture(t, "assessments"), Published: true}}
	v, err := InspectDefinition(docs[1], docs, "")
	if err != nil || v.Definition.TaskType != "planning" || len(v.ReaderContracts) != 2 || v.ReaderContracts[0].Inputs["documents"] != "Artifact[]" || !strings.Contains(v.ReaderContracts[0].Output, "$value.verdict") {
		t.Fatal(err, v)
	}
	for _, queued := range []bool{false, true} {
		launch, err := (Selection{Ref: assessments, Task: domain.TaskPlanning, Harness: "codex", Queued: queued}).Resolve(docs)
		if err != nil {
			t.Fatal(err)
		}
		p, err := PinnedImplementation(launch.Graph, launch.Snapshot, assessments, queued, false)
		if err != nil {
			t.Fatal(err)
		}
		p, err = p.WithAgents(map[string]TaskAgentSettings{"architect": {Model: "pinned"}}, domain.WorkflowPublisher{})
		if err != nil {
			t.Fatal(err)
		}
		after, err := Recompile(p.Snapshot(), p.Digest())
		if err != nil || after.Role("architect").Agent.Model != "pinned" || after.Role("architect").Owner != architect || after.Role("architect").OutputContract() != v.ReaderContracts[0].Output {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ from, to, path string }{
		{"harness: deepseek-harness", "harness: unknown", "roles.architect.harness"},
		{"effort: default", "effort: default\n    endpoint: https://invalid.example", "roles.architect"},
		{"effort: default", "effort: default\n    apiKey: forbidden", "roles.architect"},
		{"effort: default", "effort: default\n    profile: retired", "roles.architect"},
		{"model: default", "model: ''", "roles.architect.model"},
		{"effort: default", "effort: default\n    tools: all", "roles.architect"},
		{"source: Artifact", "source: Decision", "roles.architect.returns"},
		{"source: Artifact", "source: Receipt", "roles.architect.returns"},
		{"documents: $in.files", "documents: $in.prompt", "with.documents"},
		{"returns: Assessment", "returns: Risk", "steps.0.returns"},
		{"session: fresh", "session: lead", "steps.0.agent"},
		{"architect:", "security-reviewer:", "roles.security-reviewer"},
	} {
		src := strings.Replace(docs[0].Source, tc.from, tc.to, 1)
		if _, err := Compile(architect, map[string]string{architect: src}, SimulationRegistry()); err == nil || !strings.Contains(err.Error(), tc.path) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	bad := docs[1]
	bad.Source = strings.Replace(bad.Source, "reports: \"Assessment[]\"", "reports: \"Risk[]\"", 1)
	if _, err := InspectDefinition(bad, docs, ""); err == nil || !strings.Contains(err.Error(), "with.reports") {
		t.Fatal(err)
	}
}

func TestAssignedArtifacts(t *testing.T) {
	e := Effect{Inputs: Record{
		"claims":   []any{Record{"sources": []any{file, file}}},
		"text":     "other",
		"record":   Record{"Kind": "Artifact", "ID": "forged"},
		"decision": Ref{Kind: "Decision", ID: "receipt"},
	}}
	if ids := e.AssignedArtifacts(); len(ids) != 1 || !ids[file.ID] {
		t.Fatalf("unexpected assigned artifacts: %v", ids)
	}
}

func TestFreshRoleSubmission(t *testing.T) {
	r := compileFixture(t, architect, map[string]string{architect: fixture(t, "architecture")}).Role("architect")
	e := Effect{Inputs: Record{"nested": []any{Record{"file": file}}}}
	for _, bad := range []string{
		`{"verdict":"unknown","risks":[]}`,
		`{"verdict":"revise","risks":[]}`,
		`{"verdict":"clear","risks":[],"receipt":true}`,
		`{"verdict":"revise","risks":[{"source":"fake","detail":"unsafe"}]}`,
		`{"verdict":"revise","risks":[{"source":{"Kind":"Artifact","ID":"file-1"},"detail":"unsafe"}]}`,
		`{"verdict":"revise","risks":[{"source":"file-1","detail":"unsafe","mitigation":1}]}`,
	} {
		d, err := Import(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.BindSubmission(e, d.Fields); err == nil || !strings.Contains(err.Error(), "result") {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestLocalRoleCannotBeOverridden(t *testing.T) {
	child := Definition{Ref: architect, Source: fixture(t, "architecture"), Published: true}
	parent := Definition{Ref: assessments, Source: fixture(t, "assessments")}
	parent.Presets = []Preset{{Role: "architect", Harness: "codex", Model: "other", Effort: "high", Instructions: "other"}}
	if _, err := InspectDefinition(parent, []Definition{child}, ""); err == nil {
		t.Fatal("caller changed callee profile")
	}
	parent.Presets = nil
	parent.Source = strings.Replace(parent.Source, "reporter:", "architect:", 1)
	if _, err := InspectDefinition(parent, []Definition{child}, ""); err == nil || !strings.Contains(err.Error(), "roles.architect") {
		t.Fatal(err)
	}
	child.Presets = []Preset{{Role: "architect", Harness: "codex", Model: "other", Effort: "high", Instructions: "other"}}
	if _, err := InspectDefinition(child, nil, ""); err == nil || !strings.Contains(err.Error(), "roles.architect") {
		t.Fatal(err)
	}
}

func TestReviewConstraintUsesResolvedContract(t *testing.T) {
	for _, pair := range [][2]string{{"Metrics", "ReviewResult"}, {"ReviewResult", "Metrics"}, {"ReviewResult", "ReviewResult"}} {
		src := `apiVersion: ao/v1
id: team.metrics@1
types:
  ReviewResult: {line: Int}
  Metrics: {line: Int}
roles:
  measure:
    harness: deepseek-harness
    model: default
    effort: default
    instructions: Count lines.
    inputs: {pr: Text}
    returns: ` + pair[0] + `
inputs: {}
outputs: {line: Int}
steps:
  - id: m
    agent: measure
    session: fresh
    prompt: Return the count.
    with: {pr: sample}
    returns: ` + pair[1] + `
  - end: {line: $m.line}
`
		p := compileFixture(t, "team.metrics@1", map[string]string{"team.metrics@1": src})
		x := start(t, p, Record{}, true)
		e := x.expect(x.send(), "measure")[0]
		if p.Role(e.Name).ReviewsPR(e.Inputs) || strings.Contains(p.Role(e.Name).OutputContract(), "must be positive") {
			t.Fatal("review guidance on unrelated metrics", pair)
		}
		v, err := p.Role(e.Name).BindSubmission(e, Record{"line": 0})
		if err != nil {
			t.Errorf("%v submission: %v", pair, err)
			continue
		}
		x.send(reply(e, v))
		if x.s.Outcome != "success" || x.s.Outputs["line"] != 0 {
			t.Errorf("%v reduction: %v", pair, x.s.Failures)
		}
	}
	src := catalogue(t)
	// An alias of the genuine host contract must keep its positive-line rule.
	src[panel] = strings.ReplaceAll(src[panel], "ReviewResult", "Vote")
	p := compileFixture(t, panel, src)
	if !p.Role(readers[0]).ReviewsPR(panelInputs()) || !strings.Contains(p.Role(readers[0]).OutputContract(), "must be positive") {
		t.Fatal("missing finding line guidance")
	}
	r := review(-1, false)
	if _, err := p.Role(readers[0]).BindSubmission(Effect{}, r); err == nil {
		t.Fatal("accepted nonpositive finding line")
	}
	x := start(t, p, panelInputs(), true)
	e := x.expect(x.send(), readers...)[0]
	x.send(reply(e, r))
	if !strings.Contains(x.s.Failures[e.Path], "positive line") {
		t.Fatal("reducer missed invalid finding", x.s.Failures)
	}
}

func TestRejectObsoleteAgentGraph(t *testing.T) {
	if _, err := Recompile(`{"Version":1}`, "obsolete"); err == nil || !strings.Contains(err.Error(), "unsupported workflow reducer") {
		t.Fatal(err)
	}
}

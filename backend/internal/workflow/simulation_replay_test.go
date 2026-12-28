package workflow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func sampleDefinitions(t *testing.T) []Definition {
	docs := Builtins()
	for id, source := range catalogue(t) {
		if id != implementation {
			docs = append(docs, Definition{Ref: id, Source: source, Published: true})
		}
	}
	return docs
}
func simulateExample(t *testing.T, docs []Definition, in SimulationRequest, status string) SimulationTrace {
	t.Helper()
	v, err := Simulate(t.Context(), "demo", docs, in)
	require.NoError(t, err)
	require.Equal(t, status, v.Status, v.Reason)
	again, err := Simulate(t.Context(), "demo", docs, in)
	require.NoError(t, err)
	require.Equal(t, v, again)
	return v
}

func exportSample(t *testing.T, name string, v SimulationTrace) {
	if dir := os.Getenv("AO_WORKFLOW_TEST_INSPECTIONS"); dir != "" {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "try-"+name+".json"), b, 0600))
	}
}

func answersOf(v SimulationTrace) []SampleAnswer {
	var answers []SampleAnswer
	for _, s := range v.Steps {
		if s.Answer != nil {
			answers = append(answers, *s.Answer)
		}
	}
	return answers
}

func TestWorkflowSimulation(t *testing.T) {
	docs := sampleDefinitions(t)
	src := catalogue(t)
	for _, tc := range []struct{ id, name, status string }{
		{spec, approveExample, "success"}, {spec, rejectExample, "rejected"}, {spec, reviseExample, "success"}, {spec, exhaustExample, "exhausted"},
		{design, approveExample, "waiting"}, {design, rejectExample, "rejected"}, {design, exhaustExample, "exhausted"},
		{research, researchExample, "success"}, {research, emptyExample, "invalid"},
		{panel, missingExample, "unanswered"}, {panel, reviewsExample, "success"}, {panel, changesExample, "success"},
		{implementation, openExample, "waiting"}, {implementation, checkExample, "success"}, {implementation, unknownExample, "unanswered"}, {implementation, cancelExample, "cancelled"},
		{custom, changesExample, "unanswered"},
	} {
		t.Run(tc.id+tc.name, func(t *testing.T) {
			in := SimulationRequest{Source: src[tc.id], Prompt: "Check uploads", Files: []string{"policy.md", "design.md"}, Scenario: tc.name}
			v := simulateExample(t, docs, in, tc.status)
			in.Snapshot, in.Answers = v.Snapshot, answersOf(v)
			require.Equal(t, v, simulateExample(t, docs, in, tc.status))
			switch tc.name {
			case rejectExample:
				if tc.id == spec {
					exportSample(t, "reject", v)
				}
			case reviseExample:
				exportSample(t, "revise", v)
				in.Answers = in.Answers[:2]
				in.Answers[1].Notes = "Check files of exactly 20 MB and explain why."
				changed := simulateExample(t, docs, in, "success")
				exportSample(t, "notes", changed)
				var writers []*SampleRequest
				for _, s := range changed.Steps {
					if s.Request != nil && s.Request.Kind == "file" {
						writers = append(writers, s.Request)
					}
				}
				require.Len(t, writers, 2)
				require.Equal(t, canonical(in.Answers[1].Notes), writers[1].Inputs["changes"])
				require.Equal(t, changed.Steps[1].Output, writers[1].Inputs["previous"])
				require.NotEqual(t, writers[0].Key, writers[1].Key)
				in.Source = strings.Replace(in.Source, "repeat: 3", "repeat: 1", 1)
				_, err := Simulate(t.Context(), "demo", docs, in)
				require.ErrorContains(t, err, "out of date")
				in.Snapshot, in.Answers = "", nil
				simulateExample(t, docs, in, "exhausted")
			case exhaustExample:
				require.Equal(t, 3, strings.Count(canonical(v), `"kind":"decision"`))
			case missingExample:
				exportSample(t, "missing", v)
				require.Len(t, in.Answers, 3)
				require.Contains(t, in.Answers[0].Value, "compliance")
				key := v.Steps[3].Request.Key
				report := sampleReview("security", false)
				report["approved"] = true
				in.Answers = append(in.Answers, SampleAnswer{Key: key, Value: canonical(report)})
				simulateExample(t, docs, in, "invalid")
				report["approved"] = false
				in.Answers[3].Value = canonical(report)
				fixed := simulateExample(t, docs, in, "success")
				out := fixed.Steps[len(fixed.Steps)-1].Output
				require.Less(t, strings.Index(out, "general"), strings.Index(out, "security"))
				require.Contains(t, out, `"approved":false`)
				exportSample(t, "fixed", fixed)
			case emptyExample:
				exportSample(t, "missing-input", v)
				require.Empty(t, v.Steps)
				require.Equal(t, "min_items", v.InputIssues[0].Code)
				require.Equal(t, 0, *v.InputIssues[0].Actual)
			case researchExample:
				in.Answers = in.Answers[:1]
				in.Answers[0].Value = strings.Replace(in.Answers[0].Value, "sample:policy.md", "sample:foreign", 1)
				require.Contains(t, simulateExample(t, docs, in, "invalid").Reason, "unverified source")
			case checkExample:
				require.Contains(t, canonical(v), "Would merge")
				require.Contains(t, canonical(v), "corrected-B")
				exportSample(t, "merge", v)
			case unknownExample:
				require.Contains(t, v.Reason, "unknown")
			case changesExample:
				if tc.id == custom {
					require.Contains(t, canonical(v), "ao.submitReview")
				}
			}
		})
	}
	proposal := simulateExample(t, docs, SimulationRequest{Source: fixture(t, "proposal"), Prompt: "Check uploads", Scenario: exhaustExample}, "exhausted")
	exportSample(t, "proposal", proposal)
}

func TestWorkflowSimulationAgents(t *testing.T) {
	docs := Builtins()
	templates := TemplateCatalogue{}
	for _, ref := range []string{"team.impact@2", "team.impact@3", "team.impact@4"} {
		source := strings.ReplaceAll(fixture(t, "guide-1"), "team.impact@2", ref)
		if ref == "team.impact@3" {
			source = strings.ReplaceAll(source, "integration risks", "migration risks")
		}
		if ref == "team.impact@4" {
			source = strings.Replace(source, "inputs:", "inputs:\n  design: Artifact", 1)
		}
		templates[ref] = Template{Ref: ref, Source: source, Published: true}
	}
	AttachTemplates(docs, templates)
	in := SimulationRequest{Source: strings.NewReplacer("  impact:", "  analyst:", "agent: impact", "agent: analyst").Replace(fixture(t, "guide-2")), Prompt: "Check uploads"}
	for _, version := range []string{"2", "3"} {
		in.Source = strings.Replace(in.Source, "impact@2", "impact@"+version, 1)
		v := simulateExample(t, docs, in, "success")
		exportSample(t, "v"+version, v)
		r := v.Steps[0].Request.Reader
		require.Equal(t, "analyst", r.Role)
		require.Equal(t, version == "3", strings.Contains(r.Instructions, "migration"))
		if version == "2" {
			detached, err := Independent(in.Source, "analyst", "", templates)
			require.NoError(t, err)
			local, _ := Import(in.Source)
			local.Fields["agents"].(Record)["analyst"] = detached.Definition
			inline := simulateExample(t, docs, SimulationRequest{Source: local.Canonical(), Prompt: in.Prompt}, "success")
			exportSample(t, "independent", inline)
			independent := inline.Steps[0].Request.Reader
			require.Empty(t, independent.Template)
			require.Equal(t, r.Instructions, independent.Instructions)
			require.Equal(t, v.Steps[0].Request.Inputs, inline.Steps[0].Request.Inputs)
			require.Equal(t, v.Steps[0].Request.Contract, inline.Steps[0].Request.Contract)
			require.Equal(t, v.Steps[len(v.Steps)-1].Output, inline.Steps[len(inline.Steps)-1].Output)
		}
	}
	in.Source = strings.Replace(in.Source, "impact@3", "impact@4", 1)
	_, err := Simulate(t.Context(), "demo", docs, in)
	require.ErrorContains(t, err, "design")
	source := strings.Replace(fixture(t, "architecture"), "validate:", "validate:\n  Risk: {eq: [$value.detail, urgent]}", 1)
	copy, err := Independent(source, "architect", "", nil)
	require.NoError(t, err)
	templates["team.analysis@1"] = Template{Ref: "team.analysis@1", Source: copy.Source("team.analysis@1"), Published: true}
	doc, _ := Import(source)
	doc.Fields["agents"] = Record{"architect": Record{"template": "team.analysis@1"}}
	for _, src := range []string{source, doc.Canonical()} {
		in = SimulationRequest{Source: src, Files: []string{"policy.md"}}
		v := simulateExample(t, docs, in, "unanswered")
		in.Snapshot = v.Snapshot
		in.Answers = []SampleAnswer{{Key: v.Steps[0].Request.Key, Value: `{"verdict":"revise","risks":[{"detail":"bad","source":"sample:policy.md"}]}`}}
		require.Contains(t, simulateExample(t, docs, in, "invalid").Reason, "risks.0")
		in.Answers[0].Value = strings.Replace(in.Answers[0].Value, "bad", "urgent", 1)
		simulateExample(t, docs, in, "success")
		in.Answers[0].Key = "forged"
		_, err = Simulate(t.Context(), "demo", docs, in)
		require.ErrorContains(t, err, "stale")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Simulate(ctx, "demo", docs, in)
	require.ErrorIs(t, err, context.Canceled)
}

func TestWorkflowSimulationNestedOwners(t *testing.T) {
	docs := sampleDefinitions(t)
	src := catalogue(t)
	// The child has a newer version with a different question, and shares
	// its local agent name with two sites in the parent.
	child := strings.ReplaceAll(src[spec], "specification-writer:", "impact-reader:")
	child = strings.ReplaceAll(child, "agent: specification-writer", "agent: impact-reader")
	for i, d := range docs {
		if d.Ref == spec {
			docs[i].Source = child
		}
	}
	docs = append(docs, Definition{Ref: "team.specification@2", Published: true, Source: strings.NewReplacer(spec, "team.specification@2", "ready to use", "different").Replace(child)})
	root := strings.Replace(src[design], "ao.test-reader@1", "ao.impact-reader@1", 1)
	in := SimulationRequest{Source: root, Scenario: reviseExample, Prompt: "compare"}
	v := simulateExample(t, docs, in, "waiting")
	var agents []*SampleRequest
	for _, step := range v.Steps {
		if step.Request != nil && step.Request.Reader != nil {
			agents = append(agents, step.Request)
		}
	}
	require.Len(t, agents, 4)
	require.Equal(t, agents[0].Reader.Template, agents[1].Reader.Template)
	require.Equal(t, agents[0].Reader.Role, agents[2].Reader.Role)
	require.Equal(t, spec, agents[2].Reader.Workflow)
	require.NotContains(t, canonical(v), "different")
	seen := map[string]bool{}
	for _, r := range agents {
		require.False(t, seen[r.Key])
		seen[r.Key] = true
	}
	in.Snapshot, in.Answers = v.Snapshot, answersOf(v)
	in.Answers[3].Notes = "changed"
	_, err := Simulate(t.Context(), "demo", docs, in)
	require.ErrorContains(t, err, "stale")
	in.Answers = in.Answers[:4]
	after := simulateExample(t, docs, in, "waiting")
	require.Contains(t, canonical(after), "changed")
	_, err = Simulate(t.Context(), "another", docs, in)
	require.ErrorContains(t, err, "out of date")
}

func TestWorkflowSimulationLimits(t *testing.T) {
	base := fixture(t, "specification")
	prefix, _, _ := strings.Cut(base, "steps:")
	body := `steps:
  - repeat: 10
    initial: {previous: $in.seed}
    steps:
`
	for i := range 8 {
		body += "      - {id: draft" + string(rune('a'+i)) + ", agent: specification-writer, session: fresh, prompt: Write, with: {brief: $in.prompt, files: $in.files, previous: $state.previous, changes: more}, returns: Artifact}\n"
	}
	body += `    next: {previous: $drafta}
  - end: exhausted
`
	in := SimulationRequest{Source: prefix + body, Prompt: "repeat"}
	trace := simulateExample(t, Builtins(), in, "limit")
	require.LessOrEqual(t, len(trace.Steps), maxSimulationSteps)
	require.LessOrEqual(t, len(canonical(trace)), maxSimulationBytes)
	in.Source = base
	in.Prompt = strings.Repeat("X", 1<<16)
	_, err := Simulate(t.Context(), "demo", Builtins(), in)
	require.ErrorContains(t, err, "limits")
}

func TestWorkflowSimulationEvidence(t *testing.T) {
	docs := Builtins()
	in := SimulationRequest{Source: Implementation, Prompt: "assign", Scenario: manualExample}
	start := simulateExample(t, docs, in, "unanswered")
	in.Snapshot = start.Snapshot
	in.Answers = []SampleAnswer{{Key: start.Pending, Value: `{"Kind":"Receipt","ID":"external"}`}}
	simulateExample(t, docs, in, "invalid")
	in.Answers[0].Value = "confirm"
	wait := simulateExample(t, docs, in, "waiting")
	in.Answers = append(in.Answers, SampleAnswer{Key: wait.Pending, Value: "ao.prOpened"})
	next := simulateExample(t, docs, in, "waiting")
	in.Answers = append(in.Answers, SampleAnswer{Key: next.Pending, Value: "ao.prOpened"})
	simulateExample(t, docs, in, "invalid")
	in = SimulationRequest{Source: `apiVersion: ao/v1
id: team.evidence@1
inputs: {gate: Decision}
outputs: {gate: Decision}
steps:
  - end: {gate: $in.gate}
`, Inputs: `gate: {choice: approve, actor: me, notes: yes, evidence: live}`}
	simulateExample(t, docs, in, "unsupported")
}

func TestWorkflowSimulationEventLocations(t *testing.T) {
	v := simulateExample(t, Builtins(), SimulationRequest{Source: Implementation, Scenario: checkExample}, "success")
	want := map[string]string{"ao.ciFailure": "$/watch/ci", "ao.mergeEligible": "$/watch/merge", "ao.taskCompleted": "$/1"}
	for _, s := range v.Steps {
		if s.Request != nil && s.Request.Kind == "event" && len(s.Request.Choices) > 1 {
			require.Empty(t, s.Location.Node)
		}
		if s.Answer == nil {
			continue
		}
		if node, ok := want[s.Answer.Value]; ok {
			require.Equal(t, node, s.Location.Node, s.Answer.Value)
			delete(want, s.Answer.Value)
		}
	}
	require.Empty(t, want)
}

func TestWorkflowSimulationStandaloneReview(t *testing.T) {
	doc, err := Import(fixture(t, "panel"))
	require.NoError(t, err)
	first := doc.Fields["steps"].([]any)[0].(Record)["parallel"].([]any)[0]
	doc.Fields["outputs"] = Record{"review": "ReviewResult"}
	doc.Fields["steps"] = []any{first, Record{"end": Record{"review": "$general"}}}
	in := SimulationRequest{Source: doc.Canonical(), Scenario: changesExample}
	result := simulateExample(t, Builtins(), in, "success")
	require.Contains(t, result.Steps[len(result.Steps)-1].Output, `"approved":false`)
	in.Scenario = missingExample
	waiting := simulateExample(t, Builtins(), in, "unanswered")
	require.Equal(t, waiting.Steps[0].Request.Key, waiting.Pending)
	require.Empty(t, answersOf(waiting))
}

func TestWorkflowSimulationDraftBufferPin(t *testing.T) {
	in := SimulationRequest{Source: fixture(t, "specification"), Scenario: approveExample}
	in.Snapshot = simulateExample(t, Builtins(), in, "success").Snapshot
	in.Source = "# unsaved comment\n" + in.Source
	_, err := Simulate(t.Context(), "demo", Builtins(), in)
	require.ErrorContains(t, err, "out of date")
}

func TestOpenResearchSimulation(t *testing.T) {
	docs := Builtins()
	src := fixture(t, "open-research")
	const question = "How could Agent Orchestrator support its desktop experience on foldable Android phones? Compare options, risks and next steps."
	for _, tc := range []struct{ name, status string }{
		{questionExample, "success"}, {conflictExample, "success"}, {limitedExample, "success"},
		{noAccessExample, "insufficient"}, {noFindingsExample, "insufficient"},
		{missingSourceExample, "unanswered"}, {invalidSourceExample, "invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := SimulationRequest{Source: strings.Replace(src, openResearch, "lab.handsets@9", 1), Prompt: question, Scenario: tc.name}
			trace := simulateExample(t, docs, in, tc.status)
			in.Answers, in.Snapshot = answersOf(trace), trace.Snapshot
			require.Equal(t, trace, simulateExample(t, docs, in, tc.status))
			var writer *SampleRequest
			for _, step := range trace.Steps {
				if req := step.Request; req != nil {
					require.Equal(t, canonical(question), req.Inputs["question"])
					require.Equal(t, "[]", req.Inputs["context"])
					if req.Kind == "file" {
						writer = req
					}
				}
			}
			if tc.status != "success" {
				require.Nil(t, writer)
				require.NotContains(t, canonical(trace), "sample:output")
				if tc.status == "insufficient" {
					require.Equal(t, "lab.handsets@9", trace.Exit.Workflow)
					require.Contains(t, trace.Reason, "no supported findings")
					exportSample(t, "no-sources", trace)
				} else {
					require.Nil(t, trace.Exit)
					require.NotContains(t, canonical(trace), "no supported findings")
					require.NotEmpty(t, trace.Pending)
				}
				return
			}
			require.NotNil(t, writer)
			require.Len(t, in.Answers, 4)
			if tc.name == conflictExample {
				require.Contains(t, writer.Inputs["evidence"], "challenges")
				exportSample(t, "investigation", trace)
			}
			if tc.name == limitedExample {
				require.Contains(t, writer.Inputs["evidence"], "No measurements")
			}
			in.Answers = in.Answers[:1]
			in.Answers[0].Value = strings.Replace(in.Answers[0].Value, "https://example.org/design-study", "javascript:alert(1)", 1)
			hostile := simulateExample(t, docs, in, "success")
			require.Contains(t, canonical(hostile), "javascript:alert(1)")
			in.Answers[0].Value = strings.Replace(in.Answers[0].Value, `"javascript:alert(1)"`, `{"Kind":"Artifact","ID":"forged"}`, 1)
			simulateExample(t, docs, in, "invalid")
		})
	}
	negative := SimulationRequest{Source: fixture(t, "research"), Scenario: noClaimsExample, Prompt: question, Files: []string{"first.md", "second.md"}}
	trace := simulateExample(t, docs, negative, "insufficient")
	require.Len(t, answersOf(trace), 2)
	require.Contains(t, trace.Reason, "readers found no evidence")
}

func TestStandaloneResearchSimulation(t *testing.T) {
	doc, err := Import(fixture(t, "open-research"))
	require.NoError(t, err)
	reader := doc.Fields["steps"].([]any)[0].(Record)["parallel"].([]any)[0].(Record)
	doc.Fields["steps"] = []any{reader, Record{"end": Record{"evidence": "$" + reader["id"].(string)}}}
	delete(doc.Fields["outputs"].(Record), "briefing")
	agents := doc.Fields["agents"].(Record)
	name := reader["agent"].(string)
	doc.Fields["agents"] = Record{name: agents[name]}
	for _, tc := range []struct{ scenario, status string }{
		{missingSourceExample, "unanswered"}, {invalidSourceExample, "invalid"},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			trace := simulateExample(t, Builtins(), SimulationRequest{Source: doc.Canonical(), Prompt: "Compare options", Scenario: tc.scenario}, tc.status)
			require.NotEmpty(t, trace.Pending)
		})
	}
}

func TestWorkflowSimulationRenamedLaunchPorts(t *testing.T) {
	in := SimulationRequest{Source: fixture(t, "workflows-ui30-launch"), Prompt: "Compare", Scenario: researchExample}
	for _, n := range []int{0, 1, 2, 1} {
		in.Files = []string{"one.txt", "two.txt"}[:n]
		status := "invalid"
		if n == 2 {
			status = "success"
		}
		trace := simulateExample(t, Builtins(), in, status)
		require.Equal(t, "question", trace.PromptPort)
		require.Equal(t, "documents", trace.FilesPort)
		if n < 2 {
			require.Empty(t, trace.Steps)
			require.Len(t, trace.InputIssues, 1)
			require.Equal(t, n, *trace.InputIssues[0].Actual)
		}
	}
}

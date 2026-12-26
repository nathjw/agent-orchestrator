package workflow

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func architectureDocs(t *testing.T) map[string]string {
	t.Helper()
	docs := map[string]string{}
	for _, file := range []string{"architecture", "assessments"} {
		data, err := os.ReadFile("../../workflow/testdata/" + file + ".yaml")
		must(t, err)
		docs["team."+file+"@1"] = string(data)
	}
	return docs
}

func TestArchitectureJoinRecovery(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		h := fixture(t, implementation, false)
		plan, err := flow.Compile("team.assessments@1", architectureDocs(t), flow.SimulationRegistry())
		must(t, err)
		h.launch.Plan = plan
		h.start()
		first, second := h.claim("architect"), h.claim("architect")
		if first.Effect.Inputs["brief"] != "test" || second.Effect.Inputs["brief"] != "Check failure recovery." {
			t.Fatal(first, second)
		}
		a, b := first, second
		if reverse {
			a, b = b, a
		}
		complete := func(c Claim) {
			out := Result{NotAccepted: true, Failure: "launch refused"}
			if c.Effect.Path != second.Effect.Path {
				out = submission(h.id, c.Effect, plan.EffectRole(c.Effect), `{"verdict":"clear","risks":[]}`)
			}
			must(t, h.finish(h.ctx, c, out))
		}
		complete(a)
		h.restart()
		complete(b)
		retry := h.claim("architect")
		if retry.Effect.Attempt != 2 || retry.Effect.Path != second.Effect.Path {
			t.Fatal(retry)
		}
		// Exhaustion must not expose a partial list to the writer.
		complete(retry)
		if len(h.view().State.Failures) != 1 || len(h.view().Commands) != 0 {
			t.Fatal(h.view().State)
		}
		_, err = h.Replay(h.ctx, h.id)
		must(t, err)

		h = fixture(t, implementation, false)
		pin := h.pin("input document")
		h.launch.Pins = []Pin{pin}
		h.launch.Inputs["files"] = []any{pin.Ref()}
		h.launch.Plan = plan
		h.start()
		a, b = h.claim("architect"), h.claim("architect")
		if reverse {
			a, b = b, a
		}
		for i, c := range []Claim{a, b} {
			if i == 1 {
				h.restart()
			}
			payload := `{"verdict":"clear","risks":[]}`
			if c.Effect.Inputs["brief"] == "test" {
				payload = `{"verdict":"revise","risks":[{"detail":"risk","source":"` + pin.Ref().ID + `"}]}`
			}
			out := submission(h.id, c.Effect, plan.EffectRole(c.Effect), payload)
			must(t, h.finish(h.ctx, c, out))
		}
		writer := h.claim("reporter")
		want := flow.Record{"safe": false, "reports": []any{
			flow.Record{"verdict": "revise", "risks": []any{flow.Record{"detail": "risk", "source": pin.Ref()}}},
			flow.Record{"verdict": "clear", "risks": []any{}},
		}}
		if flow.Identity(want) != flow.Identity(writer.Effect.Inputs) {
			t.Fatal("unstable joined inputs", writer)
		}
		h.write(writer, "summary")
		_, err = h.Replay(h.ctx, h.id)
		must(t, err)
	}
}

func TestArchitectureCatalogueAndReader(t *testing.T) {
	h := fixture(t, implementation, false)
	must(t, h.Store.UpsertProject(h.ctx, domain.ProjectRecord{ID: "project", Kind: domain.ProjectKindScratch, Path: h.dir, RegisteredAt: h.now}))
	docs := architectureDocs(t)
	var requested, recovery, writer atomic.Int32
	respond := func(system string, data assignment) string {
		if len(data.Files) != 1 {
			t.Error("unexpected context", data)
		}
		var id string
		for k := range data.Files {
			id = k
		}
		if strings.HasPrefix(system, "Summarise") {
			writer.Add(1)
			if len(data.Inputs) != 2 || data.Inputs["safe"] != false {
				t.Error(data)
			}
			reports := data.Inputs["reports"].([]any)
			if reports[0].(flow.Record)["verdict"] != "revise" || reports[1].(flow.Record)["verdict"] != "clear" {
				t.Error(reports)
			}
			return `{"content":"revise the design"}`
		}
		if !strings.Contains(system, "mitigation") || !strings.Contains(system, "$value.verdict") || strings.Contains(system, "Check failure recovery.") || len(data.Inputs) != 2 {
			t.Error(system, data)
		}
		if data.Inputs["brief"] == "Check failure recovery." {
			recovery.Add(1)
			return `{"verdict":"clear","risks":[]}`
		}
		if requested.Add(1) == 1 {
			id = "fabricated"
		}
		return `{"verdict":"revise","risks":[{"detail":"shared state","source":"` + id + `"}]}`
	}
	testReaders(t, respond)
	h.Agents.(*controlledAgents).correctSubmission = respond
	h.Agents.(*controlledAgents).onAssignment = func(ctx context.Context, id domain.SessionID, request string, data assignment) {
		if data.Inputs["reports"] != nil {
			// The writer only gets the citation nested in reports[].risks[].
			for ref := range data.Files {
				got, err := h.AgentArtifact(ctx, id, request, ref, 0)
				if err != nil || string(got) != "source" {
					t.Errorf("nested citation read failed: %v", err)
				}
			}
		}
	}
	const ref = "team.assessments@1"
	for _, id := range []string{"team.architecture@1", ref} {
		preview, err := h.Store.EditWorkflow(h.ctx, "project", "preview", "", flow.Definition{Ref: id, Source: docs[id]})
		must(t, err)
		_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", preview.Definition)
		must(t, err)
	}
	queued, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Task: domain.TaskPlanning, Harness: "codex", Queued: true})
	must(t, err)
	host := livePlanning(h, ref)
	next := strings.NewReplacer("architecture@1", "architecture@2", "Assess architecture", "NEW instructions").Replace(docs["team.architecture@1"])
	_, err = h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: "team.architecture@2", Source: next})
	must(t, err)
	pinned, err := flow.PinnedImplementation(queued.Graph, queued.Snapshot, ref, true, false)
	must(t, err)
	if !strings.HasPrefix(pinned.Role(flow.AgentKey("team.architecture@1", "architect")).Instructions, "Assess architecture") || pinned.Role(flow.AgentKey("team.architecture@1", "architect")).Agent == nil {
		t.Fatal("lost queued profile")
	}
	for range 6 {
		advanceLive(h, host)
	}
	view, err := h.InspectRun(h.ctx, h.id.Root, nil)
	must(t, err)
	if requested.Load() != 2 || recovery.Load() != 1 || writer.Load() != 1 || len(view.Blockers) > 0 {
		t.Fatal(view, requested.Load(), recovery.Load(), writer.Load())
	}
}

func performancePanel(t *testing.T) map[string]string {
	sources := panelSources(t)
	const caller = "team.implementation@1"
	const panel = "team.review-panel@1"
	sources[caller] = strings.Replace(sources[caller], "[general, intent, compliance, security]", "[general, intent, compliance, security, performance-reviewer]", 1)
	sources[panel] = strings.NewReplacer("agents:", `agents:
  performance-reviewer:
    harness: claude-code
    model: performance-model
    effort: default
    instructions: Check the diff for performance regressions.
    inputs: {pr: PullRequest}
    returns: ReviewResult`, "steps:", `steps:
  - id: prepared
    transform: {target: $in.pr}`,
		"    join: all", `      - id: performance
        agent: performance-reviewer
        session: fresh
        prompt: Check for quadratic work.
        with: {pr: $prepared.target}
        returns: ReviewResult
    join: all`).Replace(sources[panel])
	return sources
}

func TestPerformancePanelAuthority(t *testing.T) {
	const caller = "team.implementation@1"
	const panel = "team.review-panel@1"
	for _, tc := range []struct{ id, from, to string }{
		{caller, "pr: $pr", "pr: $in.plan"},
		{caller, ", performance-reviewer", ""},
		{caller, "performance-reviewer", "rogue"},
		{panel, "target: $in.pr", "target: $in.spec"},
		{panel, "pr: $prepared.target", "pr: $in.spec"},
		{panel, "agent: performance-reviewer", "agent: general"},
	} {
		src := performancePanel(t)
		src[tc.id] = strings.Replace(src[tc.id], tc.from, tc.to, 1)
		if _, err := flow.Compile(caller, src, flow.SimulationRegistry()); err == nil {
			t.Fatal(tc)
		}
	}
}

func TestArchitectureQueue(t *testing.T) {
	docs := architectureDocs(t)
	var reads, writes atomic.Int32
	testReaders(t, func(system string, data assignment) string {
		if strings.HasPrefix(system, "Summarise") {
			writes.Add(1)
			return `{"content":"ready"}`
		}
		if !strings.HasPrefix(system, "Assess architecture") || len(data.Files) > 0 {
			t.Error(system, data)
		}
		reads.Add(1)
		return `{"verdict":"clear","risks":[]}`
	})
	const ref = "team.assessments@1"
	l := launchQueueWithReviewer(t, false, beforeTick, ref, domain.TaskPlanning, "",
		flow.Definition{Ref: "team.architecture@1", Source: docs["team.architecture@1"]},
		flow.Definition{Ref: ref, Source: docs[ref]})
	h := l.h
	l.host.Versions = artifactversions.New(h.Store, h.dir, nil)
	for range 5 {
		advanceLive(h, l.host)
	}
	task, _, err := h.Store.GetTaskWorkflow(h.ctx, h.id.Root)
	must(t, err)
	if reads.Load() != 2 || writes.Load() != 1 || l.lead.sends != 0 || !task.OutputReady || len(h.view().Signals) != 0 || h.view().State.Plan != l.item.Settings.WorkflowSnapshot {
		t.Fatalf("reads=%d writes=%d state=%+v", reads.Load(), writes.Load(), h.view().State.Failures)
	}
}

func TestArchitectureMalformedReplies(t *testing.T) {
	p, err := flow.Compile("team.architecture@1", architectureDocs(t), flow.SimulationRegistry())
	must(t, err)
	for _, payload := range []string{`{"verdict":"clear","risks":[],"risks":[]}`, `{} {}`, `{"verdict":"clear","risks":[]}` + strings.Repeat(" ", 256<<10), `{"verdict":"clear","risks":[],"Decision":{"choice":"approve"}}`} {
		if r := submission(Run{}, flow.Effect{}, p.Role(flow.AgentKey("team.architecture@1", "architect")), payload); r.NotAccepted || r.Failure == "" || r.Value != nil {
			t.Fatal(r)
		}
	}
}

func TestWorkflowReviewPromptBinding(t *testing.T) {
	const ref = "team.review-panel@1"
	types, _, _ := strings.Cut(panelSources(t)[ref], "\nagents:")
	for _, tc := range []struct {
		name, port, binding string
		comparison          bool
	}{
		{"omitted", "PullRequest?", "{}", false},
		{"absent", "PullRequest?", "{pr: $in.missing}", false},
		{"unrelated", "Text", "{pr: local}", false},
		{"other record", "Finding", "{pr: $in.finding}", false},
		{"assigned", "PullRequest?", "{pr: $in.target}", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := types + `
agents:
  assessor:
    harness: codex
    model: default
    effort: default
    instructions: Review the supplied change.
    inputs: {pr: "` + tc.port + `"}
    returns: ReviewResult
inputs: {target: PullRequest, missing: "PullRequest?", finding: Finding}
outputs: {report: ReviewResult}
steps:
  - id: check
    agent: assessor
    session: fresh
    prompt: Check for regressions.
    with: ` + tc.binding + `
    returns: ReviewResult
  - end: {report: $check}
`
			plan, err := flow.Compile(ref, map[string]string{ref: src}, flow.SimulationRegistry())
			must(t, err)
			pr := flow.Record{"url": "https://github.com/org/repo/pull/1", "repository": "org/repo", "base": "A", "head": "B"}
			finding := flow.Record{"file": "file", "severity": "low", "description": "issue", "recommendation": "fix"}
			state, err := flow.Start(plan, "run", flow.Record{"target": pr, "finding": finding}, flow.Record{"assign": true}, 0)
			must(t, err)
			d := flow.Decide(plan, state, flow.RecordedInput{Sequence: 1, Now: 1})
			if len(d.Effects) != 1 {
				t.Fatal(d)
			}
			e := d.Effects[0]
			prompt := systemPrompt(plan.EffectRole(e), e, "wf-agent-test")
			if strings.Contains(prompt, "Ignore local edits") != tc.comparison ||
				strings.Contains(prompt, "assigned base and head commits") != tc.comparison ||
				!strings.Contains(prompt, "Leave the shared checkout and branch unchanged") {
				t.Fatal(prompt)
			}
		})
	}
}

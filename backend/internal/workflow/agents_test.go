package workflow

import (
	"fmt"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/stretchr/testify/require"
)

func TestWorkflowTemplateContracts(t *testing.T) {
	const ref = "team.architect@2"
	source := strings.Replace(fixture(t, "architecture"), "roles:", "agents:", 1)
	source = strings.Replace(source, "types:", `types:
  Unrelated: {ignored: Text}`, 1)
	source = strings.Replace(source, "validate:", "validate:\n  Risk: {eq: [$value.detail, urgent]}", 1)
	independent, err := Independent(source, "architect", "", nil)
	require.NoError(t, err)
	require.Len(t, independent.Types, 2)
	require.Len(t, independent.Validate, 2)
	require.NotContains(t, independent.Source(ref), "Unrelated")
	require.NotContains(t, independent.Source(ref), "Identify concrete")
	r := SimulationRegistry()
	r.Templates = map[string]string{ref: independent.Source(ref)}
	doc, err := Import(source)
	require.NoError(t, err)
	doc.Fields["agents"] = Record{"architect": Record{"template": ref}}
	inline, err := Compile(architect, map[string]string{architect: source}, r)
	require.NoError(t, err)
	linked, err := Compile(architect, map[string]string{architect: doc.Canonical()}, r)
	require.NoError(t, err)
	key := AgentKey(architect, "architect")
	require.Equal(t, inline.Role(key).OutputContract(), linked.Role(key).OutputContract())
	require.NotContains(t, inline.Snapshot(), ref)
	for _, p := range []Plan{inline, linked} {
		p, err = Recompile(p.Snapshot(), p.Digest())
		require.NoError(t, err)
		x := start(t, p, brief(), true)
		e := x.expect(x.send(), "architect")[0]
		role := p.EffectRole(e)
		for _, detail := range []string{"bad", "urgent"} {
			v, err := role.BindSubmission(e, Record{"verdict": "revise", "risks": []any{Record{"detail": detail, "source": file.ID}}})
			if detail == "bad" {
				require.ErrorContains(t, err, "result.risks.0")
				continue
			}
			require.NoError(t, err)
			require.Equal(t, file, v.(Record)["risks"].([]any)[0].(Record)["source"])
		}
	}
	catalogue := TemplateCatalogue{ref: {Ref: ref, Source: r.Templates[ref], Published: true}}
	copy, err := Independent("types: {Risk: {wrong: Bool}}", "", ref, catalogue)
	require.NoError(t, err)
	require.Equal(t, []string{"Risk"}, copy.Conflict)
	require.Equal(t, []string{"Assessment"}, copy.Add)
	for _, bad := range []string{
		strings.Replace(doc.Canonical(), "urgent", "different", 1),
		strings.Replace(doc.Canonical(), "Text?", "Text", 1),
		strings.Replace(doc.Canonical(), "Risk[]", "Risk?[]", 1),
	} {
		_, err = Compile(architect, map[string]string{architect: bad}, r)
		require.ErrorContains(t, err, "agent architect, step check")
		require.ErrorContains(t, err, "returns")
	}
}

func TestWorkflowAgentBoundary(t *testing.T) {
	const ref = "team.impact@2"
	const root = "team.check-change@1"
	template := fixture(t, "guide-1")
	for _, extra := range []string{"apiKey: secret", "permissions: auto", "steps: []", "template: team.other@1", "id: team.overwrite@1", "types: {A: {v: B}, B: {v: A}}", "types: {A: {v: Decision}}", "types: {A: {v: Missing}}", "validate: {Missing: true}"} {
		_, err := PreviewTemplate(ref, template+extra+"\n")
		require.Error(t, err, extra)
	}
	for _, bad := range []string{"Receipt", "Artifact?", "Decision", "Settlement", "Missing"} {
		_, err := PreviewTemplate(ref, strings.Replace(template, "returns: Artifact", "returns: "+bad, 1))
		require.Error(t, err, bad)
	}
	r := SimulationRegistry()
	r.Templates = map[string]string{ref: template}
	source := fixture(t, "guide-2")
	for _, pair := range [][2]string{
		{"agents:", "roles: {}\nagents:"}, {"impact:", "task.lead:"}, {"agent: impact", "agent: impact-reader"},
		{ref, "team.impact"}, {ref, "team.impact@latest"}, {ref, "team.impact@3"}, {ref, "../a@2"}, {ref, ref + "\n    effort: low"},
		{"agent: impact", "agent: team.impact@2"}, {"session: fresh", "session: lead"},
		{"brief: $in.prompt", "brief: $in.files"}, {"inputs: {brief: Text", "inputs: {brief: Receipt"},
	} {
		_, err := Compile(root, map[string]string{root: strings.Replace(source, pair[0], pair[1], 1)}, r)
		require.Error(t, err, pair)
	}
	p, err := Compile(root, map[string]string{root: source}, r)
	require.NoError(t, err)
	r.Templates["unused@1"] = "malformed"
	r.Roles["unused"] = Role{Model: "irrelevant"}
	other, err := Compile(root, map[string]string{root: source}, r)
	require.NoError(t, err)
	require.Equal(t, p.Digest(), other.Digest())
	for _, value := range []string{ref, "integration risks", "codex", "Artifact[]"} {
		_, err = Recompile(strings.Replace(p.Snapshot(), value, "tampered", 1), p.Digest())
		require.Error(t, err, value)
	}
}

func TestWorkflowScopedCalls(t *testing.T) {
	const root = "team.root@1"
	src := map[string]string{}
	for _, owner := range []string{root, "team.child@1", "team.child@2", "team.grand@1"} {
		body := "  - {id: check, agent: impact, session: fresh, prompt: Inspect, with: {}, returns: Text}\n"
		end := "$check"
		extra := ""
		if owner == root {
			extra = "  one: {template: team.text@1}\n  two: {template: team.text@1}\n"
			body += `  - id: group
    parallel:
      - {id: first, call: team.child@1, with: {}}
      - {id: second, call: team.child@2, with: {}}
      - {id: again, call: team.child@1, with: {}}
    join: all
  - id: aliases
    parallel:
      - {id: a, agent: one, session: fresh, prompt: First, with: {}, returns: Text}
      - {id: b, agent: two, session: fresh, prompt: Second, with: {}, returns: Text}
    join: all
`
		} else if strings.Contains(owner, "child") {
			body += "  - {id: nested, call: team.grand@1, with: {}}\n"
		}
		src[owner] = fmt.Sprintf(`apiVersion: ao/v1
id: %s
agents:
  impact: {harness: codex, model: %s, effort: default, instructions: %s, inputs: {}, returns: Text}
%sinputs: {}
outputs: {answer: Text}
steps:
%s  - end: {answer: %s}
`, owner, owner, owner, extra, body, end)
	}
	r := SimulationRegistry()
	r.Templates = map[string]string{"team.text@1": `{apiVersion: ao/v1, id: team.text@1, harness: codex, model: default, effort: high, instructions: Read, inputs: {}, returns: Text}`}
	p, err := Compile(root, src, r)
	require.NoError(t, err)
	settings := map[string]TaskAgentSettings{}
	for _, a := range p.Readers() {
		settings[a.Key()] = TaskAgentSettings{Model: a.Model, AccountID: a.Workflow + " " + a.Role}
	}
	require.Len(t, settings, 6)
	p, err = p.WithAgents(settings, domain.WorkflowPublisher{})
	require.NoError(t, err)
	require.Len(t, p.describe().Assignments, 9)
	x := start(t, p, Record{}, true)
	seen := map[string]string{}
	d := x.send()
	for _, count := range []int{1, 3, 3, 2} {
		require.Len(t, d.Effects, count)
		var replies []Response
		for i := count - 1; i >= 0; i-- {
			e := d.Effects[i]
			a := p.EffectRole(e)
			require.Equal(t, e.Workflow+" "+e.Name, a.Agent.AccountID)
			if e.Name == "impact" {
				require.Equal(t, e.Workflow, a.Instructions)
			}
			require.NotContains(t, seen, e.Key)
			seen[e.Key] = e.Path
			replies = append(replies, reply(e, e.Key))
		}
		x.p, err = Recompile(x.p.Snapshot(), x.p.Digest())
		require.NoError(t, err)
		d = x.send(replies...)
	}
	require.Equal(t, "success", d.State.Outcome)
	for key, path := range seen {
		require.Equal(t, key, d.State.Results[path])
	}
}

func TestWorkflowReviewReaderOutsidePanel(t *testing.T) {
	src := catalogue(t)
	d, err := Import(src[panel])
	require.NoError(t, err)
	agents := Record{}
	for _, name := range readers {
		r := SimulationRegistry().Roles[name]
		agents[name] = Record{"inputs": r.Inputs, "returns": "ReviewResult", "instructions": name, "harness": "codex", "model": "panel", "effort": "high"}
	}
	d.Fields["agents"] = agents
	src[panel] = d.Canonical()
	caller, err := Import(src[custom])
	require.NoError(t, err)
	caller.Fields["watch"].([]any)[0].(Record)["steps"].([]any)[1].(Record)["roster"] = []any{readers[0], readers[1], readers[2], readers[3]}
	// Same name and genuine ReviewResult shape, separate local assignment.
	caller.Fields["types"], caller.Fields["validate"] = d.Fields["types"], d.Fields["validate"]
	caller.Fields["agents"] = Record{readers[0]: Record{"inputs": Record{}, "returns": "ReviewResult", "instructions": "Local review", "harness": "codex", "model": "local", "effort": "high"}}
	caller.Fields["steps"] = append([]any{Record{"id": "local", "agent": readers[0], "session": "fresh", "prompt": "Review", "with": Record{}, "returns": "ReviewResult"}}, caller.Fields["steps"].([]any)...)
	src[custom] = caller.Canonical()
	p := compileFixture(t, custom, src)
	require.Len(t, p.Readers(), 5)
	require.Equal(t, readers, p.PanelRoles())
	require.Equal(t, "panel", p.PanelRole(readers[0]).Model)
	x := start(t, p, panelInputsForTask(), true)
	e := x.expect(x.send(), readers[0])[0]
	require.True(t, p.EffectRole(e).IsReview())
	require.False(t, p.PanelMember(e))
	require.Equal(t, "local", p.EffectRole(e).Model)
}
func panelInputsForTask() Record {
	in := brief()
	in["plan"] = file
	return in
}

func TestWorkflowUnusedDeclarationsRoundTrip(t *testing.T) {
	for _, tc := range []struct{ fixture, field, owner string }{
		{"guide-2", "agents", "team.check-change@1"},
		{"architecture", "roles", ""},
	} {
		t.Run(tc.field, func(t *testing.T) {
			doc, err := Import(fixture(t, tc.fixture))
			require.NoError(t, err)
			id := doc.Fields["id"].(string)
			doc.Fields[tc.field].(Record)["unused"] = Record{"harness": "codex", "model": "default", "effort": "high", "instructions": "Reserved for later", "inputs": Record{}, "returns": "Text"}
			r := SimulationRegistry()
			r.Templates = map[string]string{"team.impact@2": fixture(t, "guide-1")}
			p, err := Compile(id, map[string]string{id: doc.Canonical()}, r)
			require.NoError(t, err)
			require.NotContains(t, p.snapshot.Registry.Roles, AgentKey(tc.owner, "unused"))
			restored, err := Recompile(p.Snapshot(), p.Digest())
			require.NoError(t, err)
			require.Equal(t, p.Snapshot(), restored.Snapshot())
		})
	}
}

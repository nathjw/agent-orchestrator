package workflow

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	implementation = "ao.implementation@1"
	panel          = "team.review-panel@1"
	design         = "team.design-first@1"
	research       = "team.research@1"
	spec           = "team.specification@1"
	custom         = "team.implementation@1"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func catalogue(t *testing.T) map[string]string {
	src := map[string]string{implementation: Implementation, panel: fixture(t, "panel"), design: fixture(t, "design"), research: fixture(t, "research"), spec: fixture(t, "specification")}
	prefix, _, _ := strings.Cut(Implementation, "  - id: review")
	_, suffix, _ := strings.Cut(Implementation, "  - id: ci")
	handler := strings.ReplaceAll(strings.TrimSpace(fixture(t, "replacement")), "\n", "\n    ")
	src[custom] = strings.NewReplacer(implementation, custom, "Artifact?", "Artifact").Replace(prefix) + "  - " + handler + "\n  - id: ci" + suffix
	return src
}
func compileFixture(t *testing.T, id string, src map[string]string) Plan {
	t.Helper()
	p, err := Compile(id, src, SimulationRegistry())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCompileReferences(t *testing.T) {
	src := catalogue(t)
	for _, id := range keys(src) {
		p := compileFixture(t, id, src)
		q := compileFixture(t, id, p.snapshot.Sources)
		if p.Digest() != q.Digest() {
			t.Fatal("unstable snapshot", id)
		}
	}
	src[design] = strings.ReplaceAll(src[design], implementation, custom)
	compileFixture(t, design, src)
}
func TestMalformed(t *testing.T) {
	for _, tc := range []struct{ id, from, to string }{
		{spec, "repeat: 3", "repeat: 11"},
		{spec, "notes: $decision.notes", "notes: $draft"},
		{spec, "requireNotes: [revise]", "requireNotes: [maybe]"},
		{spec, "$decision.choice", "$decision.missing"},
		{spec, "returns: Artifact", "returns: Decision"},
		{spec, "notes: \"\"", "notes: &alias foo"},
		{spec, "notes: \"\"", "notes: !!str foo"},
		{spec, "notes: \"\"", "notes: a, notes: b"},
		{spec, "steps:", "authority: write\nsteps:"},
		{research, "types:", "types:\n  Artifact: {name: Text}"},
		{research, "source: Artifact", "source: Claim"},
		{design, "$in.prompt", "$tests"},
		{design, "team.specification@1", design},
		{design, "team.specification@1", "unknown@2"},
		{design, "$design.spec", "$design.approval"},
		{design, "[opened, ready, merged]", "[missing]"},
		{design, "join: all", "join: any"},
		{design, "files: $context.files", "other: $context.files"},
		{panel, "diff: $in.diff", "diff: $security"},
		{panel, "$value.approved", "true"},
		{panel, "session: fresh", "session: lead"},
		{panel, "$reviews[].approved", "$reviews[].summary"},
		{panel, "{all:", "{script:"},
		{implementation, "ao.merge\n", "ao.elevate\n"},
		{implementation, "if: $ctx.assign", "if: 'true'"},
		{implementation, "event: ao.ciFailure", "event: ao.reviewTarget"},
		{implementation, "  - id: closed", "  - id: work2\n    agent: task.lead\n    session: lead\n    prompt: fake\n    with: {brief: $in.prompt, files: $in.files}\n    returns: Receipt\n  - id: closed"},
		{custom, `plan: "Artifact"`, `plan: "Artifact?"`},
	} {
		src := catalogue(t)
		if !strings.Contains(src[tc.id], tc.from) {
			t.Fatal(tc.from)
		}
		src[tc.id] = strings.Replace(src[tc.id], tc.from, tc.to, 1)
		if _, err := Compile(tc.id, src, SimulationRegistry()); err == nil || !strings.Contains(err.Error(), "$.") {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	for _, mutate := range []func(*Registry){
		func(r *Registry) { r.Limit = 4 },
		func(r *Registry) { r.RequiredSignal = "missing" },
		func(r *Registry) { r.RequiredAction = "other" },
		func(r *Registry) { a := r.Actions["ao.merge"]; a.Version++; r.Actions["ao.merge"] = a },
		func(r *Registry) { a := r.Roles["impact-reader"]; a.Isolated = false; r.Roles["impact-reader"] = a },
	} {
		r := SimulationRegistry()
		mutate(&r)
		if _, err := Compile(design, catalogue(t), r); err == nil {
			t.Fatal("accepted invalid grant")
		}
	}
}

func ref(kind, id string) Ref { return Ref{Kind: kind, ID: id} }

var source = ref("Snapshot", "source-B")
var file = ref("Artifact", "file-1")

func brief() Record { return Record{"prompt": "test", "files": []any{file}} }
func panelInputs() Record {
	return Record{"head": ref("Head", "B"), "diff": ref("Artifact", "diff-B"), "source": source, "prompt": "test", "files": []any{file}, "spec": ref("Artifact", "plan")}
}

type simulation struct {
	*testing.T
	p     Plan
	s     RunState
	trace []string
}

func start(t *testing.T, p Plan, in Record, assign bool) *simulation {
	t.Helper()
	s, err := Start(p, "run", in, Record{"assign": assign, "source": source}, 10)
	if err != nil {
		t.Fatal(err)
	}
	return &simulation{T: t, p: p, s: s}
}
func (x *simulation) step(in RecordedInput) Decision {
	x.Helper()
	in.Sequence = x.s.Sequence + 1
	if in.Now == 0 {
		in.Now = x.s.Now + 1
	}
	before := canonical(x.s)
	d := Decide(x.p, x.s, in)
	if canonical(d) != canonical(Decide(x.p, x.s, in)) || canonical(x.s) != before {
		x.Fatal("impure decision")
	}
	x.s = d.State
	for _, tr := range d.Transitions {
		x.trace = append(x.trace, strings.TrimSpace(strings.Join([]string{tr.Path, tr.Reason, tr.Key}, " ")))
	}
	return d
}
func reply(e Effect, result any) Response {
	r := Response{Key: e.Key, Result: result}
	if v, ok := result.(Ref); ok && v.Kind == "Artifact" {
		r.Issued = &v
	}
	return r
}
func (x *simulation) send(rs ...Response) Decision { return x.step(RecordedInput{Responses: rs}) }
func (x *simulation) expect(d Decision, names ...string) []Effect {
	x.Helper()
	var got []string
	for _, e := range d.Effects {
		got = append(got, e.Name)
	}
	if !slices.Equal(names, got) {
		x.Fatalf("want %v got %v, waits %v changes %v", names, got, d.Waits, d.Transitions)
	}
	return d.Effects
}
func (x *simulation) gate(e Effect, choice, notes string) Response {
	return reply(e, Ref{"Decision", e.Key, Record{"actor": "person", "evidence": e.Evidence, "choice": choice, "notes": notes}})
}
func review(i int, approved bool) Record {
	changes := []any{}
	if !approved {
		changes = append(changes, Record{"file": "example", "line": i + 1, "severity": "high", "description": fmt.Sprint(i), "recommendation": "fix"})
	}
	return Record{"summary": fmt.Sprint(i), "approved": approved, "requiredChanges": changes, "suggestions": []any{}}
}

var readers = []string{"general-reviewer", "context-reviewer", "spec-reviewer", "security-reviewer"}

func TestPanelPermutations(t *testing.T) {
	p := compileFixture(t, panel, catalogue(t))
	count := 0
	var permutations func([]int)
	permutations = func(order []int) {
		if len(order) < 4 {
			for i := range 4 {
				if !slices.Contains(order, i) {
					permutations(append(order, i))
				}
			}
			return
		}
		for mask := range 16 {
			x := start(t, p, panelInputs(), false)
			effects := x.expect(x.send(), readers...)
			for i, want := range []string{"diff head", "brief diff files head", "diff head spec", "diff head source"} {
				if strings.Join(keys(effects[i].Inputs), " ") != want {
					t.Fatal(effects[i])
				}
			}
			var reports, changes []any
			for i := range 4 {
				report := review(i, mask&(1<<i) != 0)
				reports = append(reports, report)
				changes = append(changes, report["requiredChanges"].([]any)...)
			}
			for j, i := range order {
				x.expect(x.send(reply(effects[i], reports[i])))
				if j < 3 && x.s.Outcome != "" {
					t.Fatal("early publication")
				}
			}
			want := Record{"approved": mask == 15, "reports": reports, "requiredChanges": append([]any{}, changes...), "suggestions": []any{}}
			if canonical(x.s.Outputs["report"]) != canonical(want) {
				t.Fatalf("%v/%d: %v", order, mask, x.s)
			}
			count++
		}
	}
	permutations(nil)
	if count != 384 {
		t.Fatal(count)
	}
}
func TestBadReportsAndRetry(t *testing.T) {
	p := compileFixture(t, panel, catalogue(t))
	for _, bad := range []Record{
		{"approved": true, "requiredChanges": review(0, false)["requiredChanges"]}, {"approved": false}, {"summary": " "}, {"extra": "bad"}, {"requiredChanges": []any{true}}, {"suggestions": []any{Record{"line": 0}}}, {"approved": "true"},
	} {
		x := start(t, p, panelInputs(), false)
		effects := x.send().Effects
		report := review(1, true)
		maps.Copy(report, bad)
		x.expect(x.send(reply(effects[0], report)))
		if len(x.s.Failures) != 1 || x.s.Outcome != "" {
			t.Fatal(bad)
		}
	}
	x := start(t, p, panelInputs(), false)
	es := x.send().Effects
	e := x.expect(x.send(reply(es[0], review(0, true)), Response{Key: es[1].Key, Failure: "offline", Retryable: true}, reply(es[2], review(2, true)), reply(es[3], review(3, true))), readers[1])[0]
	if e.Attempt != 2 || e.Key == es[1].Key {
		t.Fatal(e)
	}
	x.expect(x.send(reply(es[1], review(1, true))))
	if x.s.Outcome != "" {
		t.Fatal("stale attempt")
	}
	x.expect(x.send(reply(e, review(1, true))))
	if x.s.Outcome != "success" {
		t.Fatal(x.s)
	}
}

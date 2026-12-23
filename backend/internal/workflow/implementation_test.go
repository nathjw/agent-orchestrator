package workflow

import (
	"os"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestImplementationRejectsForgedApproval(t *testing.T) {
	finding := Record{"file": "main.go", "line": 1, "severity": "high", "description": "missing check", "recommendation": "add check"}
	objection := Record{"approved": false, "requiredChanges": []any{finding}, "suggestions": []any{}, "summary": "blocked"}
	clean := Record{"approved": true, "requiredChanges": []any{}, "suggestions": []any{}, "summary": "ok"}
	receipts := []any{clean, objection}
	aggregate := Record{"reports": receipts, "requiredChanges": []any{finding}, "suggestions": []any{}, "approved": false}
	if err := VerifyPanel(receipts, aggregate); err != nil {
		t.Fatal(err)
	}
	for _, reports := range [][]any{nil, {clean}, {objection, clean}, {clean, clean}} {
		if VerifyPanel(reports, aggregate) == nil {
			t.Fatal("accepted different reports")
		}
	}
	aggregate["approved"] = true
	if VerifyPanel(receipts, aggregate) == nil {
		t.Fatal("accepted false approval")
	}
	aggregate["approved"] = false
	objection["approved"] = true
	if VerifyPanel(receipts, aggregate) == nil {
		t.Fatal("accepted inconsistent reader")
	}
}

func TestImplementationStackOrderAndPartialMerge(t *testing.T) {
	f := DeliveryFacts{Kanban: domain.KanbanReady, ReviewsKnown: true, Work: OwnedWork{Requests: Check{State: Ready}}, PRs: []domain.PRFacts{
		{URL: "repo/pull/1", SourceBranch: "child", TargetBranch: "base", HeadSHA: "A"},
		{URL: "other/pull/1", SourceBranch: "child", TargetBranch: "base", HeadSHA: "B"},
		{URL: "repo/pull/2", SourceBranch: "base", TargetBranch: "main", HeadSHA: "C"},
	}}
	p := DeliveryPolicy{Owner: Queue, ItemID: "item", Revision: 2, AutoMerge: true}
	events := DeliveryEvidence(nil, EvaluateDelivery(f, p))
	if events[0].Order <= events[2].Order || events[1].Order != 0 {
		t.Fatal(events)
	}
	f.PRs[2].Merged = true
	events = DeliveryEvidence(nil, EvaluateDelivery(f, p))
	if events[0].Order != 0 || !events[0].Check.OK() || events[2].Check.OK() || events[3].Check.OK() {
		t.Fatal(events)
	}
	f.PRs[0].Merged = true
	f.PRs[1].Closed = true
	if EvaluateDelivery(f, p).Assignment.OK() {
		t.Fatal("closed sibling released queue")
	}
	f.PRs[1].Merged = true
	if !EvaluateDelivery(f, p).Assignment.OK() {
		t.Fatal("all merged proof missing")
	}
}

// Construct the version-1 graph from canonical sources and the original
// registry, without going through today's compiler or catalogue builder.
func TestRestorePanelWithPureAggregation(t *testing.T) {
	src := catalogue(t)
	const aggregate = "team.aggregate@1"
	types, _, _ := strings.Cut(src[panel], "inputs:")
	prefix, combine, _ := strings.Cut(src[panel], "  - id: combined")
	src[aggregate] = strings.Replace(types, panel, aggregate, 1) + `inputs: {reviews: "ReviewResult[]"}
outputs: {report: PanelReport}
steps:
  - id: combined` + strings.ReplaceAll(combine, "$reviews", "$in.reviews")
	src[panel] = prefix + `  - id: aggregate
    call: team.aggregate@1
    with: {reviews: $reviews}
  - end: {report: $aggregate.report}
`
	r := projectRegistry()
	r.RequiredSignal, r.RequiredType = "ready", "ReadyProof"
	r.Primary = "operator"
	for _, name := range readers {
		role := r.Roles[name]
		role.Profile = Identity(role.Harness, "8765")
		r.Roles[name] = role
	}
	snap := Snapshot{Version: 1, Root: custom, Sources: map[string]string{}, Registry: r}
	for _, id := range []string{custom, panel, aggregate} {
		d, err := Import(src[id])
		if err != nil {
			t.Fatal(err)
		}
		snap.Sources[id] = d.Canonical()
	}
	const original = "cafae874f9e67add06e196452382056f32bc54f726630317a0dfe92a587d4277"
	if digest(snap) != original {
		t.Fatal("fixture drift", digest(snap))
	}
	p, err := PinnedImplementation(canonical(snap), original, custom, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.ReviewRoute(readers); err != nil {
		t.Fatal(err)
	}
	src[aggregate] = strings.Replace(src[aggregate], "steps:", `steps:
  - id: gate
    human: Approve?
    with: {}
    choices: [approve, reject]`, 1)
	if _, err = Compile(custom, src, r); err == nil || !strings.Contains(err.Error(), "only pure aggregation") {
		t.Fatal("unexpected validation for effect hidden in aggregate", err)
	}
}

func TestRestorePanelWithRenamedPlanInput(t *testing.T) {
	src := catalogue(t)
	src[custom] = strings.NewReplacer("  plan: \"Artifact\"", "  approvedSpec: \"Artifact\"", "$in.plan", "$in.approvedSpec").Replace(src[custom])
	src[design] = strings.Replace(src[design], implementation, custom, 1)
	src[design] = strings.Replace(src[design], "plan: $design.spec", "approvedSpec: $design.spec", 1)
	r := projectRegistry()
	r.RequiredSignal, r.RequiredType = "ready", "ReadyProof"
	r.Primary = "operator"
	lead := r.Roles["task.lead"]
	lead.Bindings = map[string]string{"brief": "in.prompt", "files": "in.files"}
	r.BindLead(lead)
	for _, name := range append([]string{"impact-reader", "test-reader", "specification-writer"}, readers...) {
		role := r.Roles[name]
		role.Profile = Identity(role.Harness, "8765")
		r.Roles[name] = role
	}
	snap := Snapshot{Version: 1, Root: design, Sources: map[string]string{}, Registry: r}
	for _, id := range []string{design, spec, custom, panel} {
		d, err := Import(src[id])
		if err != nil {
			t.Fatal(err)
		}
		snap.Sources[id] = d.Canonical()
	}
	// Verified by compiling and running this snapshot on 416474185a.
	const original = "2d3c5ea1af62dc2a7c4b5744fe5be810d65d9b85e323bfc5f9ebe2df14b01c14"
	if digest(snap) != original {
		t.Fatal("fixture drift", digest(snap))
	}
	p, err := PinnedImplementation(canonical(snap), original, design, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = p.ReviewRoute(readers); err != nil {
		t.Fatal(err)
	}
	x := start(t, p, brief(), true)
	es := x.expect(x.send(), "impact-reader", "test-reader")
	writer := x.expect(x.send(reply(es[0], ref("Artifact", "impact")), reply(es[1], ref("Artifact", "tests"))), "specification-writer")[0]
	approved := ref("Artifact", "approved")
	gate := x.send(reply(writer, approved)).Effects[0]
	work := x.expect(x.send(x.gate(gate, "approve", "")), "task.lead")[0]
	x.expect(x.send(ack(work)))
	reserve := x.expect(x.step(facts(bHead, "reviewTarget")), "ao.reserveReview")[0]
	in := panelInputs()
	pass := Ref{"ReviewPass", "pass", Record{"head": in["head"], "diff": in["diff"], "source": source}}
	agents := x.expect(x.send(reply(reserve, pass)), readers...)
	if work.Inputs["plan"].(Ref).ID != approved.ID || agents[2].Inputs["spec"].(Ref).ID != approved.ID {
		t.Fatal("approved artifact changed")
	}
}

// Matching the port type alone cannot justify replacing the lead's plan.
func TestPanelRejectsDifferentSpecInput(t *testing.T) {
	src := catalogue(t)
	src[custom] = strings.Replace(src[custom], "  plan:", "  other: Artifact\n  plan:", 1)
	src[custom] = strings.Replace(src[custom], "spec: $in.plan", "spec: $in.other", 1)
	if _, err := Compile(custom, src, projectRegistry()); err == nil || !strings.Contains(err.Error(), "with.spec: expected $in.plan") {
		t.Fatal(err)
	}
}

func TestPanelTransformedEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, leadSource, leadBinding, panelSource string
		wantError                                  bool
	}{
		{"same plan", "$in.plan", "$chosen.doc", "$in.plan", false},
		{"different plan", "$in.other", "$chosen.doc", "$in.plan", true},
		{"forwarded plan", "$in.other", "$forwarded.plan", "$in.other", false},
		{"same local name and input", "$in.other", "$forwarded.plan", "$chosen.doc", false},
		{"same local name but different input", "$in.plan", "$forwarded.plan", "$chosen.doc", true},
		{"unproven plan", "$draft", "$forwarded.plan", "$in.plan", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := catalogue(t)
			prepare := `      - id: chosen
        transform: {doc: ` + tc.leadSource + `}
      - id: forwarded
        transform: {plan: $chosen.doc}
      - id: work`
			if tc.leadSource == "$draft" {
				prepare = `      - id: draft
        agent: specification-writer
        session: fresh
        prompt: Write a document.
        with: {brief: $in.prompt, files: $in.files, changes: ""}
        returns: Artifact
` + prepare
			}
			src[custom] = strings.NewReplacer(
				"  plan:", "  other: Artifact\n  plan:",
				"      - id: work", prepare,
				"plan: $in.plan", "plan: "+tc.leadBinding,
				"      - id: panel", "      - id: chosen\n        transform: {doc: $in.other}\n      - id: panel",
				"spec: $in.plan", "spec: "+tc.panelSource,
			).Replace(src[custom])
			_, err := Compile(custom, src, projectRegistry())
			if tc.wantError {
				if err == nil || !strings.Contains(err.Error(), "with.spec") {
					t.Fatalf("expected spec provenance error, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPresetPanelRejectionReplayV1(t *testing.T) {
	src := catalogue(t)
	src[panel] = strings.Replace(src[panel], "end: {report: $combined}", "end: rejected", 1)
	in := brief()
	in["plan"] = ref("Artifact", "plan")
	x := start(t, compileFixture(t, custom, src), in, false)
	reserve := x.expect(x.step(facts(a, "reviewTarget")), "ao.reserveReview")[0]
	pass := Ref{"ReviewPass", "pass", Record{"head": ref("Head", "A"), "diff": ref("Artifact", "diff-A"), "source": ref("Snapshot", "source-A")}}
	agents := x.expect(x.send(reply(reserve, pass)), readers...)
	replies := make([]Response, len(agents))
	for i, e := range agents {
		replies[i] = reply(e, review(i, true))
	}
	rejected := x.send(replies...)
	replaced := x.step(facts(bHead, "reviewTarget"))
	x.expect(replaced, "ao.reserveReview")
	// Original transitions and waits recorded with 416474185a, in the
	// same JSON representation compared by Coordinator.Replay.
	want, err := os.ReadFile("testdata/panel-rejection-v1.trace")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join([]string{canonical(rejected.Transitions), canonical(rejected.Waits), canonical(replaced.Transitions), canonical(replaced.Waits), ""}, "\n")
	if got != string(want) {
		t.Fatalf("version-1 panel replay diverged on rejection or replacement: %v / %v", rejected.Transitions, replaced.Transitions)
	}
}

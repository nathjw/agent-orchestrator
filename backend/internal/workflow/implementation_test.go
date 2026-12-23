package workflow

import (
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

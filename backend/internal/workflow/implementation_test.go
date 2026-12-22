package workflow

import (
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

package shadow

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestParityDetectsDifferences(t *testing.T) {
	due := time.Unix(60, 0)
	ok := flow.Check{State: flow.Ready, Reason: "eligible"}
	f := flow.Evidence("ao.reviewBatch", ok, "pass", flow.HeadSubject(nil, "a", "A"), flow.HeadSubject(nil, "b", "B"))
	heads := map[string]string{"b": "B", "a": "A"}
	if !Review(f, ok, heads, due, due) || Review(f, ok, heads, due.Add(-time.Nanosecond), due) || Review(f, ok, map[string]string{"a": "A"}, due, due) {
		t.Fatal("review clock or targets")
	}
	if Compare(f, "ao.requestNativeReview", flow.Check{State: flow.Ready, Reason: "running"}) {
		t.Fatal("reason")
	}
	p := flow.DeliveryPolicy{Owner: flow.Queue, ItemID: "item"}
	in := flow.DeliveryFacts{PRs: []domain.PRFacts{{URL: "a", HeadSHA: "A"}, {URL: "b", HeadSHA: "B"}}}
	d := flow.EvaluateDelivery(in, p)
	d.Targets[0], d.Targets[1] = d.Targets[1], d.Targets[0]
	d.Targets[0].ApprovalID = "new"
	_, before := Counts()
	Delivery(in, p, d, false)
	if _, after := Counts(); after != before {
		t.Fatal("order or generated id")
	}
	d.Targets = d.Targets[:1]
	Delivery(in, p, d, true)
	if _, after := Counts(); after == before {
		t.Fatal("missing head")
	}
}

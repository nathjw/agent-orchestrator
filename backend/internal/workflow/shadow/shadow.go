// Package shadow compares one legacy selection boundary at a time. No store,
// clock, runtime, SCM client, receipt writer or activity adapter is reachable.
package shadow

import (
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

var builtin = sync.OnceValues(func() (flow.Plan, error) {
	const id = "ao.implementation@1"
	r := flow.ImplementationRegistry()
	r.BindLead(flow.Role{Harness: "shadow", Model: "shadow", Effort: "default", Instructions: "redacted", Context: "selected", Isolated: true})
	return flow.Compile(id, map[string]string{id: flow.Implementation}, r)
})

type Selection struct {
	Operation, Key, Reason string
	State                  flow.State
}

// Evaluate compares candidates independently. Resource serialization across
// candidates is a dispatch constraint and cannot remove one from this set.
func Evaluate(f flow.Fact, assign bool) Selection {
	p, err := builtin()
	if err != nil {
		return Selection{Reason: err.Error()}
	}
	state, err := flow.Start(p, "shadow", flow.Record{"prompt": "redacted", "files": []any{}}, flow.Record{"assign": assign}, 0)
	if err != nil {
		return Selection{Reason: err.Error()}
	}
	in := flow.RecordedInput{Sequence: 1}
	if f.Name != "" {
		in.Facts = []flow.Fact{f}
		in.Subjects = f.Subjects
	}
	d := flow.Decide(p, state, in)
	if len(d.Effects) == 1 {
		e := d.Effects[0]
		key := e.Occurrence
		for _, v := range e.Inputs {
			if ref, ok := v.(flow.Ref); ok && ref.ID != key {
				return Selection{Reason: "wrong input"}
			}
		}
		return Selection{e.Name, key, f.Check.Reason, flow.Ready}
	}
	if len(d.Signals) == 1 {
		s := d.Signals[0]
		return Selection{s.Name, s.Occurrence, f.Check.Reason, flow.Ready}
	}
	if d.State.Outcome == "success" {
		if r, ok := d.State.Outputs["result"].(flow.Ref); ok {
			return Selection{"settled", r.ID, f.Check.Reason, flow.Ready}
		}
	}
	for _, w := range d.Waits {
		if w.Key == f.Key() {
			return Selection{"", w.Key, w.Reason, f.Check.State}
		}
	}
	return Selection{}
}

var compared, mismatches atomic.Uint64

func Counts() (uint64, uint64) { return compared.Load(), mismatches.Load() }

// Compare has no control over the legacy caller. Only aggregate counters
// survive, never prompts, credentials or provider payloads.
func Compare(f flow.Fact, operation string, legacy flow.Check) bool {
	key := f.Key()
	if f.Name == "" {
		key = ""
	}
	if !legacy.OK() {
		operation = ""
	}
	got := Evaluate(f, operation == "task.lead")
	return record(got == (Selection{operation, key, legacy.Reason, legacy.State}))
}

func record(matched bool) bool {
	compared.Add(1)
	if !matched {
		mismatches.Add(1)
	}
	return matched
}

// Review compares projected subjects against the planner's full target set.
// Running-only reconciliation has no new targets. Test the sampled clock,
// never elapsed shadow evaluation time.
func Review(f flow.Fact, legacy flow.Check, heads map[string]string, now, due time.Time) bool {
	projected := map[string]string{}
	for _, sub := range f.Subjects {
		if url, ok := strings.CutPrefix(sub.Scope, "pr/"); ok {
			projected[url] = sub.Identity
		}
	}
	valid := maps.Equal(projected, heads)
	if legacy.OK() {
		valid = valid && !now.Before(due)
	}
	if legacy.Reason == "idle_threshold_not_met" {
		valid = valid && (now.Before(due) || due.IsZero())
	}
	match := Compare(f, "ao.requestNativeReview", legacy)
	return record(valid) && match
}

func semantic(c flow.Check) flow.Check {
	c.Evidence = "" // transient request and review IDs
	return c
}

// Delivery mirrors one lazy read. A release-only read may have intentionally
// stopped before gathering any review or feedback evidence for a merge.
func Delivery(f flow.DeliveryFacts, p flow.DeliveryPolicy, legacy flow.Delivery, releasing bool) {
	d := flow.EvaluateDelivery(f, p)
	type target struct {
		url, sha string
		terminal bool
	}
	left, right := map[target]flow.Check{}, map[target]flow.Check{}
	for _, t := range legacy.Targets {
		left[target{t.URL, t.HeadSHA, t.Terminal}] = semantic(t.Eligibility)
	}
	for _, t := range d.Targets {
		right[target{t.URL, t.HeadSHA, t.Terminal}] = semantic(t.Eligibility)
	}
	record(d.Lead == legacy.Lead && d.Policy == legacy.Policy && semantic(d.Readiness) == semantic(legacy.Readiness) && semantic(d.Assignment) == semantic(legacy.Assignment) && len(d.Targets) == len(legacy.Targets) && maps.Equal(left, right))
	for i, event := range flow.DeliveryEvidence(nil, d) {
		if event.Name == "ao.mergeEligible" {
			if !releasing {
				t := d.Targets[i]
				Compare(event, "ao.merge", left[target{t.URL, t.HeadSHA, t.Terminal}])
			}
			continue
		}
		if releasing {
			op := "ready"
			if legacy.Policy.AutoMerge {
				op = "merged"
			}
			Compare(event, op, legacy.Assignment)
		}
	}
}

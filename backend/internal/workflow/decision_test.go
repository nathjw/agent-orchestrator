package workflow

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestPermissionParity(t *testing.T) {
	for _, tc := range []struct {
		name             string
		got              Check
		state            State
		reason, evidence string
	}{
		{"old consent", Consent(1, domain.TaskAutoMerge{Enabled: true, Owner: "task", Revision: 2}), Blocked, "consent_changed", ""},
		{"queue takeover", Consent(1, domain.TaskAutoMerge{Enabled: true, Owner: "queue", Revision: 1}), Blocked, "consent_changed", ""},
		{"stop and restart", QueueGeneration(2, domain.ProjectWorkQueue{Running: true, Generation: 3}), Blocked, "queue_changed", ""},
		{"checking", DirectRuntime("lead", "lead", "checking"), Unknown, "runtime_unverified", "lead"},
		{"replaced child", DirectRuntime("child", "other", "ready"), Unknown, "runtime_unverified", "child"},
		{"stopped", DirectMember(domain.SessionRecord{ID: "child", Activity: domain.Activity{State: domain.ActivityExited}}), Blocked, "member_stopped", "child"},
		{"uncertain", RequestSettlement("i", "lead", "o", []domain.CoordinationWork{{ID: "w", Phase: "finished", WakeState: "delivery_unknown"}}), Unknown, "delivery_unknown", "w"},
		{"pending first", RequestSettlement("i", "lead", "o", []domain.CoordinationWork{{ID: "a", Phase: "running"}, {ID: "w", Phase: "finished", WakeState: "delivery_unknown"}}), Blocked, "request_active", "a"},
		{"too many", RequestSettlement("i", "lead", "o", make([]domain.CoordinationWork, 1001)), Failed, "request_limit", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != (Check{State: tc.state, Reason: tc.reason, Evidence: tc.evidence}) {
				t.Fatal(tc.got)
			}
		})
	}
}

func TestCompletionParity(t *testing.T) {
	cutoff := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	merged := CompletionPR{Merged: true, TimeKnown: true, MergedAt: cutoff}
	fresh := CompletionPR{Merged: true, TimeKnown: true, MergedAt: cutoff.Add(time.Nanosecond)}
	closed := CompletionPR{Closed: true}
	for _, tc := range []struct {
		name     string
		prs      []CompletionPR
		reopened bool
		reason   string
	}{
		{"local explicit acceptance only", nil, false, "no_qualifying_merge"},
		{"manual release", []CompletionPR{{}}, false, "open_pr"},
		{"closed alone", []CompletionPR{closed}, false, "no_qualifying_merge"},
		{"closed sibling", []CompletionPR{merged, closed}, false, "prs_settled"},
		{"open sibling", []CompletionPR{fresh, {}}, true, "open_pr"},
		{"no timestamp initial", []CompletionPR{{Merged: true}}, false, "prs_settled"},
		{"no timestamp reopened", []CompletionPR{{Merged: true}}, true, "no_qualifying_merge"},
		{"reopen tie", []CompletionPR{merged}, true, "no_qualifying_merge"},
		{"fresh evidence", []CompletionPR{merged, fresh}, true, "prs_settled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := PRsSettled(tc.prs, cutoff, tc.reopened)
			if got.Reason != tc.reason || got.OK() != (tc.reason == "prs_settled") {
				t.Fatal(got)
			}
		})
	}
}

func TestEvidenceParity(t *testing.T) {
	prs := []domain.PRFacts{{URL: "p", HeadSHA: "b"}}
	p := DeliveryPolicy{Owner: Queue, AutoMerge: true, RequireFeedback: true}
	f := DeliveryFacts{Lead: "lead", PRs: prs, Kanban: domain.KanbanReady, Work: OwnedWork{Requests: Check{State: Ready}}}
	for _, tc := range []struct {
		name     string
		feedback Check
		want     Check
	}{
		{"no evidence", Check{}, Check{State: Unknown, Reason: "feedback_unknown", PRURL: "p", HeadSHA: "b"}},
		{"old evidence", Check{State: Ready, PRURL: "p", HeadSHA: "a"}, Check{State: Unknown, Reason: "feedback_unknown", PRURL: "p", HeadSHA: "b"}},
		{"current evidence still needs review read", Check{State: Ready, PRURL: "p", HeadSHA: "b"}, Check{State: Unknown, Reason: "reviews_unknown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			facts := f
			facts.Feedback = []Check{tc.feedback}
			d := EvaluateDelivery(facts, p)
			if d.Readiness != tc.want || d.Targets[0].Eligibility != tc.want || d.Assignment.OK() || facts.Feedback[0] != tc.feedback {
				t.Fatal(d)
			}
		})
	}
}

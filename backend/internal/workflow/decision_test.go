package workflow

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestPermissionParity(t *testing.T) {
	item := domain.WorkQueueItem{ID: "i", LeadSessionID: "lead", OrchestratorID: "o"}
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
		{"uncertain", RequestSettlement(item, []domain.CoordinationWork{{ID: "w", Phase: "finished", WakeState: "delivery_unknown"}}, nil), Unknown, "delivery_unknown", "w"},
		{"pending first", RequestSettlement(item, []domain.CoordinationWork{{ID: "a", Phase: "running"}, {ID: "w", Phase: "finished", WakeState: "delivery_unknown"}}, nil), Blocked, "request_active", "a"},
		{"too many", RequestSettlement(item, make([]domain.CoordinationWork, 1001), nil), Failed, "request_limit", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != (Check{State: tc.state, Reason: tc.reason, Evidence: tc.evidence}) {
				t.Fatal(tc.got)
			}
		})
	}
}

func TestRetiredSupervisorCallbackSettlement(t *testing.T) {
	item := domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead", OrchestratorID: "launcher"}
	const id = "queue-followup-item-0123456789abcdef01234567"
	for _, tc := range []struct {
		name   string
		change func(*domain.CoordinationWork, *domain.SessionRecord)
		want   State
	}{
		{"retired replacement", func(*domain.CoordinationWork, *domain.SessionRecord) {}, Ready},
		{"steer", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.Operation = "steer" }, Ready},
		{"stopped only", func(_ *domain.CoordinationWork, s *domain.SessionRecord) { s.IsTerminated = false }, Blocked},
		{"other project", func(_ *domain.CoordinationWork, s *domain.SessionRecord) { s.ProjectID = "foreign" }, Blocked},
		{"other caller", func(_ *domain.CoordinationWork, s *domain.SessionRecord) { s.Kind = domain.KindWorker }, Blocked},
		{"other target", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.TargetSessionID = "other" }, Blocked},
		{"unrelated message", func(w *domain.CoordinationWork, _ *domain.SessionRecord) {
			w.MessageMetadata.SourceKind = domain.MessageSourceAgent
		}, Blocked},
		{"unfinished", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.Phase = "running" }, Blocked},
		{"failure awaiting human intervention", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.Outcome = "failed" }, Blocked},
		{"dispatching", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.WakeState = "dispatching" }, Blocked},
		{"uncertain callback", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.WakeState = "delivery_unknown" }, Unknown},
		{"uncertain input", func(w *domain.CoordinationWork, _ *domain.SessionRecord) { w.Outcome = "delivery_unknown" }, Unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			caller := domain.SessionRecord{ID: "replacement", ProjectID: item.ProjectID, Kind: domain.KindOrchestrator,
				IsTerminated: true, Activity: domain.Activity{State: domain.ActivityExited}}
			w := domain.CoordinationWork{ID: id, CallerSessionID: caller.ID, TargetSessionID: item.LeadSessionID, Operation: "send",
				Phase: "finished", Outcome: "completed", WakeState: "pending",
				MessageMetadata: &domain.MessageMetadata{RequestID: id, WorkItemID: item.ID, SourceKind: domain.MessageSourceQueue, Intent: domain.MessageIntentWorkflowFollowup}}
			tc.change(&w, &caller)
			if got := RequestSettlement(item, []domain.CoordinationWork{w}, []domain.SessionRecord{caller}); got.State != tc.want {
				t.Fatalf("got %+v, want %s", got, tc.want)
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

package autoreview

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

func TestReviewParity(t *testing.T) {
	data, err := os.ReadFile("../workflow/testdata/review.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Reason, Head    string
		Idle, Failures, Calls int
		Disabled, Second      bool
		Status                domain.ReviewRunStatus
		Verdict               domain.ReviewVerdict
		Targets               []string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	const id = "ao.implementation@1"
	registry := workflow.SimulationRegistry()
	plan, err := workflow.Compile(id, map[string]string{id: workflow.Implementation}, registry)
	if err != nil {
		t.Fatal(err)
	}
	state, err := workflow.Start(plan, "parity", workflow.Record{"prompt": "", "files": []any{}}, workflow.Record{"assign": false}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			session := domain.SessionRecord{ID: "lead", Kind: domain.KindWorker, AutoReviewEnabled: !tc.Disabled, ReviewerHarness: domain.ReviewerCodex, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now.Add(-time.Duration(tc.Idle) * time.Second)}}
			store := &fakeStore{session: session, prs: []domain.PullRequest{{URL: "p", Number: 2, HeadSHA: "a"}}}
			if tc.Second {
				store.prs = append(store.prs, domain.PullRequest{URL: "q", Number: 1, HeadSHA: "b"})
			}
			if tc.Status != "" {
				run := domain.ReviewRun{PRURL: "p", TargetSHA: tc.Head, Status: tc.Status, Verdict: tc.Verdict, TriggerSource: domain.ReviewTriggerManual, CreatedAt: now}
				if tc.Failures > 0 {
					run.TriggerSource = domain.ReviewTriggerAuto
				}
				for range max(1, tc.Failures) {
					store.runs = append(store.runs, run)
				}
			}
			reason := SessionGate(session, now, DefaultIdleThreshold)
			var targets []string
			if reason == "" {
				d := PlanReview(store.prs, store.runs, session.ReviewerHarness)
				reason = d.Reason
				for _, target := range d.Targets {
					targets = append(targets, target.URL+"@"+target.SHA)
				}
			}
			if reason != tc.Reason || !slices.Equal(targets, tc.Targets) {
				t.Fatal(reason, targets)
			}
			// A running pass may need service reconciliation without a new request.
			subjects := []workflow.Subject{}
			for _, target := range targets {
				subjects = append(subjects, workflow.Subject{Scope: target, Identity: target, Version: 1})
			}
			in := workflow.RecordedInput{Sequence: 1, Subjects: subjects}
			if len(subjects) > 0 {
				in.Facts = []workflow.Fact{{Name: "ao.reviewBatch", Occurrence: "pass", Subjects: subjects, Value: workflow.Ref{Kind: "ReviewBatch", ID: "batch"}, Check: workflow.Check{State: workflow.Ready, Reason: reason}}}
			}
			decision := workflow.Decide(plan, state, in)
			if reason == "eligible" {
				if len(decision.Effects) != 1 || decision.Effects[0].Name != "ao.requestNativeReview" || len(decision.Effects[0].Subjects) != len(tc.Targets) {
					t.Fatal(decision)
				}
			} else if len(decision.Effects) != 0 {
				t.Fatal(decision)
			}
			trigger := &fakeTrigger{}
			want := tc.Reason
			if tc.Status == domain.ReviewRunRunning {
				trigger.result = reviewcore.TriggerResult{SkipReason: "review_running"}
			} else if tc.Calls > 0 {
				want = "triggered"
			}
			got, err := New(store, trigger, Config{Clock: func() time.Time { return now }}).EvaluateSession(t.Context(), "lead")
			if err != nil || got.Reason != want || got.Triggered != (want == "triggered") || trigger.calls != tc.Calls {
				t.Fatal(got, err, trigger.calls)
			}
		})
	}
}

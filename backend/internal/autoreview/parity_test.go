package autoreview

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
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

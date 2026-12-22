package workqueue

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// Each record has independent state/reason expectations and the entire
// ordered target list, including negative decisions and approval run IDs.
func TestDeliveryParity(t *testing.T) {
	data, err := os.ReadFile("../../workflow/testdata/delivery.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name                  string
		Policy                workflow.DeliveryPolicy
		Facts                 workflow.DeliveryFacts
		Readiness, Assignment string
		Targets               []string
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	code := func(c workflow.Check) string { return string(c.State) + "/" + c.Reason }
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			f, p := tc.Facts, tc.Policy
			got := workflow.EvaluateDelivery(f, p)
			var targets []string
			for _, target := range got.Targets {
				targets = append(targets, strings.TrimSpace(target.URL+"@"+target.HeadSHA+" "+code(target.Eligibility)+" "+target.ApprovalID))
			}
			if got.Lead != f.Lead || got.Policy != p || code(got.Readiness) != tc.Readiness || code(got.Assignment) != tc.Assignment || !slices.Equal(targets, tc.Targets) {
				t.Fatalf("got %+v, targets %v", got, targets)
			}
			// Feed the same observations through the real adapters. Model the SQL
			// current-head filter independently of the evaluator.
			svc, st, sessions, merger := directFixture()
			item := domain.WorkQueueItem{ID: p.ItemID, LeadSessionID: f.Lead, Revision: p.Revision}
			item.Settings.AutoMerge = p.AutoMerge
			item.Settings.AutoReview = p.RequireReview && p.Owner == workflow.Queue
			item.Settings.Reviewer.Harness = p.Reviewer
			st.rec.AutoReviewEnabled = p.RequireReview
			st.rec.ReviewerHarness = domain.ReviewerClaudeCode
			if p.Owner == workflow.Direct {
				st.rec.ReviewerHarness = ""
				st.projectConfig.Reviewers = []domain.ReviewerConfig{{Harness: p.Reviewer}}
			}
			if f.Held {
				st.rec.TaskLifecycle = domain.TaskOnHold
			}
			sessions.task.SessionRecord = st.rec
			sessions.task.PRs = f.PRs
			sessions.task.KanbanColumn = f.Kanban
			if f.StatusMerged {
				sessions.task.Status = domain.StatusMerged
			}
			st.reviews = nil
			for _, run := range f.Reviews {
				for _, pr := range f.PRs {
					if pr.URL == run.PRURL && pr.HeadSHA == run.HeadSHA {
						st.reviews = append(st.reviews, run.CurrentHeadReviewRun)
					}
				}
			}
			for _, m := range f.Work.Members {
				st.agents = append(st.agents, domain.SessionRecord{ID: m.ID, TaskParentID: f.Lead, Activity: domain.Activity{State: m.Activity}})
			}
			if !p.RequireFeedback {
				svc.Runtime.FeedbackReady = nil
			} else if len(f.Feedback) > 0 && f.Feedback[0].Reason == "snapshot_pending" {
				svc.Runtime.FeedbackReady = func(context.Context, domain.SessionID, string) (bool, error) {
					return false, domain.ErrReviewFeedbackSnapshotPending
				}
			}
			if ready, err := svc.Runtime.MergeReady(t.Context(), item); err != nil || ready != strings.HasPrefix(tc.Readiness, "ready/") {
				t.Fatalf("MergeReady=%v err=%v", ready, err)
			}
			if p.Owner == workflow.Queue {
				if ready, err := svc.Runtime.Ready(t.Context(), item); err != nil || ready != strings.HasPrefix(tc.Assignment, "ready/") {
					t.Fatalf("Ready=%v err=%v", ready, err)
				}
			} else {
				st.policy.Revision = p.Revision
				if _, err := svc.permitted(t.Context(), st.policy); (err == nil) != strings.HasPrefix(tc.Readiness, "ready/") {
					t.Fatalf("permitted err=%v", err)
				}
			}
			if merger.calls != 0 || st.state != "" {
				t.Fatal("read pass dispatched or recorded merge")
			}
		})
	}
}

func TestSupervisionParity(t *testing.T) {
	for _, tc := range []struct {
		name           string
		turn           domain.TurnState
		prs            []domain.PRFacts
		run            domain.CurrentHeadReviewRun
		want, boundary string
	}{
		{"missing PR", domain.TurnStateCompleted, nil, domain.CurrentHeadReviewRun{}, "needs_attention", "9dafebc464364b8b89135a68"},
		{"recovered", domain.TurnStateRecovered, nil, domain.CurrentHeadReviewRun{}, "unknown", ""},
		{"in flight", domain.TurnStateRunning, nil, domain.CurrentHeadReviewRun{}, "active", ""},
		{"pending branch", domain.TurnStateCompleted, []domain.PRFacts{{URL: "p"}}, domain.CurrentHeadReviewRun{}, "waiting", ""},
		{"panel active", domain.TurnStateCompleted, []domain.PRFacts{{URL: "p", Draft: true}}, domain.CurrentHeadReviewRun{Status: domain.ReviewRunRunning}, "active", ""},
		{"failed panel", domain.TurnStateCompleted, []domain.PRFacts{{URL: "p"}}, domain.CurrentHeadReviewRun{Status: domain.ReviewRunFailed, FailedAutoRuns: 3}, "manual_intervention", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := domain.Session{SessionRecord: domain.SessionRecord{Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}}, PRs: tc.prs}
			item := domain.WorkQueueItem{Attempt: "attempt"}
			plan := PlanSupervision(task)
			if tc.run.Status != "" {
				plan = plan.WithReviews(item, task, []domain.CurrentHeadReviewRun{tc.run})
			}
			plan = plan.WithFeedback("")
			if plan.RootFinished(false, "finished") || plan.RootFinished(true, "pending") {
				t.Fatal("premature attention")
			}
			got := plan.Attention(item, task, true, domain.ConversationTurn{ID: "t", State: tc.turn}, []domain.CoordinationWork{{ID: "request", TargetTurnID: "turn", Phase: "finished", Outcome: "completed"}})
			if got.State != tc.want || got.Boundary != tc.boundary {
				t.Fatal(got)
			}
		})
	}
}

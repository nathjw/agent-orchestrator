package workqueue

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow/shadow"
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
			before, gaps := shadow.Counts()
			shadow.Delivery(f, p, got, false)
			shadow.Delivery(f, p, got, true)
			after, newGaps := shadow.Counts()
			if newGaps != gaps || after-before < uint64(len(got.Targets)) {
				t.Fatal("shadow mismatch", tc.Name)
			}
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
					if pr.URL == run.PRURL && pr.HeadSHA == run.TargetSHA {
						st.reviews = append(st.reviews, run)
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

func deliveryStore(t *testing.T) (*sqlite.Store, domain.SessionRecord, time.Time) {
	t.Helper()
	ctx := t.Context()
	store := sqlitetest.MustOpen(t)
	now := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	if err := store.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	rec, err := store.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	return store, rec, now
}

func TestDeliveryReviewHeadChangedBetweenReads(t *testing.T) {
	ctx := t.Context()
	store, rec, now := deliveryStore(t)
	item := domain.WorkQueueItem{ID: "i", ProjectID: "p", LeadSessionID: rec.ID, Settings: domain.WorkQueueSettings{AutoMerge: true, AutoReview: true, Reviewer: domain.ReviewerConfig{Harness: domain.ReviewerCodex}}}
	task := domain.Session{SessionRecord: rec, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "pr", HeadSHA: "A"}}}
	checks := leadChecks{SessionRuntime: SessionRuntime{Store: store, Sessions: readySessions{task: task}}}
	snapshot, err := checks.leadSession(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The store now considers B current, but the earlier session read saw A.
	if err := store.WriteSCMObservation(ctx, domain.PullRequest{URL: "pr", Number: 1, SessionID: rec.ID, HeadSHA: "B", UpdatedAt: now, ObservedAt: now}, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertReview(ctx, domain.Review{ID: "review", SessionID: rec.ID, ProjectID: "p", Harness: domain.ReviewerCodex, PRURL: "pr", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.InsertReviewRun(ctx, domain.ReviewRun{ID: "pass-B", ReviewID: "review", SessionID: rec.ID, Harness: domain.ReviewerCodex, PRURL: "pr", TargetSHA: "B", Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	f := workflow.DeliveryFacts{Lead: rec.ID, Kanban: snapshot.KanbanColumn, PRs: snapshot.PRs}
	p := workflow.DeliveryPolicy{Owner: workflow.Queue, AutoMerge: true, RequireReview: true, Reviewer: domain.ReviewerCodex}
	if err := checks.collectDelivery(ctx, item, false, &f, &p); err != nil {
		t.Fatal(err)
	}
	got := workflow.EvaluateDelivery(f, p)
	if len(f.Reviews) != 1 || f.Reviews[0].TargetSHA != "B" || got.Targets[0].ApprovalID != "" || got.Readiness.OK() {
		t.Fatalf("reviews=%+v decision=%+v", f.Reviews, got)
	}
	if ready, err := checks.MergeReady(ctx, item); err != nil || ready {
		t.Fatal(ready, err)
	}
}

func TestMergeReadyFeedbackHeadChangedBetweenReads(t *testing.T) {
	svc, store, sessions, _ := directFixture()
	store.pr.HeadSHA = "B"
	// Later guards must not run once GetPR contradicts the session.
	store.requests = []domain.CoordinationWork{{ID: "later", Phase: "finished", Outcome: "delivery_unknown"}}
	item := domain.WorkQueueItem{LeadSessionID: sessions.task.ID, Settings: domain.WorkQueueSettings{AutoMerge: true}}
	checks := leadChecks{SessionRuntime: svc.Runtime}
	f := workflow.DeliveryFacts{Lead: item.LeadSessionID, Kanban: domain.KanbanReady, PRs: sessions.task.PRs}
	p := workflow.DeliveryPolicy{Owner: workflow.Direct, AutoMerge: true, RequireFeedback: true}
	if err := checks.collectDelivery(t.Context(), item, false, &f, &p); err != nil {
		t.Fatal(err)
	}
	if len(f.Feedback) != 1 || f.Feedback[0].HeadSHA != "B" || f.Feedback[0].State != workflow.Unknown || f.ReviewsKnown || f.Work.Requests.State != "" {
		t.Fatalf("unexpected feedback or later guard read: %+v", f)
	}
	if ready, err := svc.Runtime.MergeReady(t.Context(), item); err != nil || ready {
		t.Fatalf("MergeReady=%v err=%v", ready, err)
	}
}

// advancingFeedbackStore commits a new observation between the PR and
// comment reads. The writer runs independently of the reader's snapshot.
type advancingFeedbackStore struct {
	runtimeStore
	advance func() error
}

func (s *advancingFeedbackStore) ListPRComments(ctx context.Context, url string) ([]domain.PullRequestComment, error) {
	if s.advance != nil {
		if err := s.advance(); err != nil {
			return nil, err
		}
		s.advance = nil
	}
	return s.runtimeStore.ListPRComments(ctx, url)
}

func TestMergeReadyHeadChangedDuringListPRComments(t *testing.T) {
	for _, kind := range []string{"comment", "review"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			db, rec, now := deliveryStore(t)
			write := func(head string, resolved bool) error {
				pr := domain.PullRequest{URL: "pr", Number: 1, SessionID: rec.ID, HeadSHA: head, UpdatedAt: now, ObservedAt: now, ReviewObservedAt: now}
				if kind == "review" {
					pr.Review = domain.ReviewChangesRequest
					if resolved {
						pr.Review = domain.ReviewApproved
					}
					review := domain.PullRequestReview{ID: "review", Author: "reviewer", State: pr.Review, SubmittedAt: now, TargetSHA: head, AutoInjectReview: true}
					return db.WriteSCMObservation(ctx, pr, nil, []domain.PullRequestReview{review}, nil, nil, ports.ReviewWriteReplace)
				}
				comment := domain.PullRequestComment{ID: "finding", Body: "fix", File: "file.go", Line: 1, AutoInjectReview: true, Resolved: resolved}
				return db.WriteSCMObservation(ctx, pr, nil, nil, nil, []domain.PullRequestComment{comment}, ports.ReviewWriteReplace)
			}
			if err := write("A", false); err != nil {
				t.Fatal(err)
			}
			store := &advancingFeedbackStore{runtimeStore: db, advance: func() error { return write("B", true) }}
			rec.AutoReviewEnabled = false
			sessions := &readySessions{task: domain.Session{SessionRecord: rec, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "pr", HeadSHA: "A"}}}}
			r := SessionRuntime{Store: store, Sessions: sessions, FeedbackReady: func(context.Context, domain.SessionID, string) (bool, error) { return true, nil }}
			item := domain.WorkQueueItem{ID: "i", ProjectID: "p", LeadSessionID: rec.ID, Settings: domain.WorkQueueSettings{AutoMerge: true}}
			if ready, err := r.MergeReady(ctx, item); err != nil || ready || store.advance != nil {
				t.Fatalf("A received B's clearance or missed concurrent write: ready=%v err=%v", ready, err)
			}
			sessions.task.PRs[0].HeadSHA = "B"
			if ready, err := r.MergeReady(ctx, item); err != nil || !ready {
				t.Fatalf("fresh B: ready=%v err=%v", ready, err)
			}
		})
	}
}

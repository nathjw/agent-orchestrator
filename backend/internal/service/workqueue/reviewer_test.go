package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/autoreview"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/review"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
)

func TestQueuePrimaryReviewer(t *testing.T) {
	for _, tc := range []struct {
		name      string
		edit      string
		approval  domain.ReviewerHarness
		head      string
		wantReady bool
	}{
		{"changed before review", "before", domain.ReviewerCodex, "16ce038", true},
		{"cancelled former primary", "cancel", domain.ReviewerCodex, "16ce038", true},
		{"changed after approval", "after", domain.ReviewerDeepSeek, "16ce038", false},
		{"unrelated approval", "before", domain.ReviewerClaudeCode, "16ce038", false},
		{"stale approval", "before", domain.ReviewerCodex, "previous", false},
		{"cleared preference", "clear", domain.ReviewerCodex, "16ce038", true},
		{"enabled after launch", "enable", domain.ReviewerClaudeCode, "16ce038", true},
		{"enabled after launch with unrelated approval", "enable", domain.ReviewerCodex, "16ce038", false},
		{"project worker approval", "worker", domain.ReviewerClaudeCode, "16ce038", true},
		{"project worker rejects lead approval", "worker", domain.ReviewerCodex, "16ce038", false},
		{"unchanged", "", domain.ReviewerDeepSeek, "16ce038", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			s, st, _ := fixture(t)
			settings := settingsFixture()
			settings.AutoReview, settings.AutoMerge = true, true
			settings.Reviewer.Harness = domain.ReviewerDeepSeek
			if tc.edit == "clear" {
				settings.Reviewer.Harness = domain.ReviewerCodex
			}
			lateReview := tc.edit == "enable" || tc.edit == "worker"
			if lateReview {
				settings.AutoReview = false
				settings.Reviewer.Harness = ""
				config := domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}
				if tc.edit == "worker" {
					config = domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessClaudeCode}}
				}
				if ok, err := st.UpdateProjectSettings(ctx, "p", "", config); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			item, err := s.Create(ctx, "p", ItemInput{Title: "Review", ClientRequestID: "review", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement", Settings: &settings})
			if err != nil {
				t.Fatal(err)
			}
			start(t, s)
			sweep(t, s, 3)
			item = read(t, s, item.ID)
			now := time.Now().UTC()
			lead, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI,
				ClientRequestID: "work:" + domain.WorkQueueLeadRequestID(item.ID), ReviewerHarness: settings.Reviewer.Harness, AutoReviewEnabled: settings.AutoReview,
				Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			item.Phase, item.LeadSessionID = "running", lead.ID
			if err := st.UpdateWorkQueueItem(ctx, item); err != nil {
				t.Fatal(err)
			}
			item = read(t, s, item.ID)
			if lateReview {
				if ok, err := st.SetSessionAutoReview(ctx, lead.ID, true, now); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			pr := domain.PullRequest{SessionID: lead.ID, URL: "https://github.com/example/repo/pull/65", Number: 65, HeadSHA: "16ce038", CI: domain.CIPassing, Mergeability: domain.MergeMergeable, UpdatedAt: now, ObservedAt: now}
			if err := st.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
				t.Fatal(err)
			}
			engine := review.New(review.Deps{Store: st, Sessions: st, Projects: st})
			change := func(harness domain.ReviewerHarness) {
				_, err := engine.SaveTaskReviewerSettings(ctx, lead.ID, domain.TaskReviewerSettings{Reviewers: []domain.TaskReviewer{{ID: "primary", Harness: harness}}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if tc.edit == "clear" {
				change(domain.ReviewerDeepSeek)
			}
			if tc.edit == "cancel" || tc.edit == "clear" || lateReview && tc.wantReady {
				if err := st.UpsertReview(ctx, domain.Review{ID: "former", SessionID: lead.ID, ProjectID: "p", Harness: domain.ReviewerDeepSeek, PRURL: pr.URL, CreatedAt: now, UpdatedAt: now}); err != nil {
					t.Fatal(err)
				}
				if err := st.InsertReviewRun(ctx, domain.ReviewRun{
					ID: "cancelled", ReviewID: "former", SessionID: lead.ID, Harness: domain.ReviewerDeepSeek, PRURL: pr.URL,
					TargetSHA: pr.HeadSHA, Status: domain.ReviewRunCancelled, CreatedAt: now.Add(-time.Minute),
				}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.edit == "before" || tc.edit == "cancel" {
				change(domain.ReviewerCodex)
			}
			if tc.edit == "clear" {
				if ok, err := st.SetSessionReviewerConfig(ctx, lead.ID, "", domain.AgentConfig{}, now); err != nil || !ok {
					t.Fatal(ok, err)
				}
			}
			if err := st.UpsertReview(ctx, domain.Review{ID: "review", SessionID: lead.ID, ProjectID: "p", Harness: tc.approval, PRURL: pr.URL, CreatedAt: now, UpdatedAt: now}); err != nil {
				t.Fatal(err)
			}
			if err := st.InsertReviewRun(ctx, domain.ReviewRun{
				ID: "pass", ReviewID: "review", SessionID: lead.ID, Harness: tc.approval, PRURL: pr.URL, TargetSHA: tc.head,
				Status: domain.ReviewRunDelivered, Verdict: domain.VerdictApproved, CreatedAt: now,
			}); err != nil {
				t.Fatal(err)
			}
			if tc.edit == "after" {
				change(domain.ReviewerCodex)
			}
			want := settings.Reviewer.Harness
			if tc.edit == "before" || tc.edit == "after" || tc.edit == "cancel" {
				want = domain.ReviewerCodex
			}
			if lateReview {
				want = domain.ReviewerClaudeCode
			}
			roster, err := engine.TaskReviewerSettings(ctx, lead.ID)
			if err != nil || len(roster.Reviewers) == 0 || roster.Reviewers[0].Harness != want {
				t.Fatalf("roster %+v err=%v, want primary %s", roster, err, want)
			}
			planner := autoreview.New(st, func() time.Time { return now.Add(time.Hour) })
			plan, err := planner.Collect(ctx, lead.ID)
			wantDecision := "eligible"
			if tc.wantReady {
				wantDecision = "already_approved"
			}
			if err != nil || plan.Harness != want || plan.Decision.Reason != wantDecision {
				t.Errorf("auto review %s %+v %v", plan.Harness, plan.Decision, err)
			}
			sessions := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st, DataDir: t.TempDir()})
			task, err := sessions.Get(ctx, lead.ID)
			if err != nil || len(task.PRs) != 1 {
				t.Fatal(task.PRs, err)
			}
			if tc.wantReady {
				for _, project := range []domain.ProjectID{"p", ""} {
					page, err := sessions.ListPage(ctx, sessionsvc.ListFilter{ProjectID: project, Limit: 1})
					if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != task.ID {
						t.Fatalf("project %q: page=%+v err=%v", project, page, err)
					}
					card := page.Sessions[0]
					if card.KanbanColumn != domain.KanbanReady || card.KanbanColumn != task.KanbanColumn || card.DisplayStatus != task.DisplayStatus {
						t.Errorf("project %q: list=%s/%s detail=%s/%s", project, card.KanbanColumn, card.DisplayStatus, task.KanbanColumn, task.DisplayStatus)
					}
				}
			}
			rt := SessionRuntime{Store: st, Sessions: sessions}
			if lateReview {
				runs := []domain.CurrentHeadReviewRun{
					{ID: "other", Harness: domain.ReviewerCodex, Status: domain.ReviewRunCancelled},
					{ID: "primary", Harness: want, Status: domain.ReviewRunRunning},
				}
				if progress := PlanSupervision(task).WithReviews(item, task, runs).Result; progress.State != "active" {
					t.Errorf("supervision %+v", progress)
				}
			}
			d, err := rt.Delivery(ctx, item)
			if err != nil || d.Policy.Reviewer != want || d.Readiness.OK() != tc.wantReady {
				t.Errorf("delivery %+v %v", d, err)
			}
			status, err := st.TaskAutoMerge(ctx, lead.ID)
			if err != nil || status.State != "pending" {
				t.Fatal(status, err)
			}
			wantReason := "Managed by the work queue: running"
			if !tc.wantReady {
				wantReason = "Waiting for approval from " + string(want) + " on PR #65 at 16ce038."
			}
			if status.Reason != wantReason {
				t.Errorf("got %q, want %q", status.Reason, wantReason)
			}
			guardErr := rt.queueGuard(ctx, item, view(t, s).Queue.Generation, task.PRs[0])
			if tc.wantReady && guardErr != nil || !tc.wantReady && !errors.Is(guardErr, prsvc.ErrPRPreconditions) {
				t.Fatalf("final merge guard returned %v, want ready=%t", guardErr, tc.wantReady)
			}
			if lateReview && tc.wantReady {
				// The inherited harness must follow later project edits without
				// persisting a preference on the lead.
				config := domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}
				if ok, err := st.UpdateProjectSettings(ctx, "p", "", config); err != nil || !ok {
					t.Fatal(ok, err)
				}
				current, found, err := st.GetSession(ctx, lead.ID)
				if err != nil || !found || current.ReviewerHarness != "" || item.Settings.PrimaryReviewer(current) != domain.ReviewerCodex {
					t.Fatalf("updated project reviewer: saved=%q effective=%q found=%v err=%v", current.ReviewerHarness, item.Settings.PrimaryReviewer(current), found, err)
				}
			}
			if read(t, s, item.ID).Settings.Reviewer.Harness != settings.Reviewer.Harness {
				t.Fatal("changed launch snapshot")
			}
		})
	}
}

func TestQueuePrimaryReviewerFinalGuard(t *testing.T) {
	r, st, sessions, scm := autoMergeFixture(t)
	sessions.task.WorkQueueOwned = true
	scm.beforeRead = func() { sessions.task.ReviewerHarness = domain.ReviewerCodex }
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.reads == 0 || scm.merges != 0 {
		t.Fatal(scm.reads, scm.merges, err)
	}
}

func TestQueuePrimaryReviewerReconciliation(t *testing.T) {
	r, st, sessions, scm := autoMergeFixture(t)
	st.item.Settings.Reviewer.Harness = domain.ReviewerDeepSeek
	sessions.task.WorkQueueOwned = true
	sessions.task.ReviewerHarness = domain.ReviewerCodex
	sessions.task.Activity.State = domain.ActivityIdle
	st.reviews[0].Harness = domain.ReviewerCodex
	st.reviews[0].Status = domain.ReviewRunRunning
	st.reviews[0].Verdict = domain.VerdictNone
	if p, err := r.Progress(t.Context(), st.item); err != nil || p.State != "active" {
		t.Fatal("supervision missed active primary", p, err)
	}
	st.reviews[0].Status = domain.ReviewRunComplete
	st.reviews[0].Verdict = domain.VerdictApproved
	attempted, err := r.MergeReady(t.Context(), st.item)
	if err == nil && attempted {
		err = r.exerciseQueueGuard(t.Context(), st.item, st.queue.Generation)
	}
	if err != nil || !attempted || scm.merges != 1 {
		t.Fatalf("existing approval did not merge on next pass: attempted=%v merges=%d err=%v", attempted, scm.merges, err)
	}
}

type switchDuringReviews struct {
	*mergeStore
	switchPrimary func()
}

func (s *switchDuringReviews) ListCurrentHeadReviewRunsForSession(ctx context.Context, id domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	if s.switchPrimary != nil {
		s.switchPrimary()
		s.switchPrimary = nil
	}
	return s.mergeStore.ListCurrentHeadReviewRunsForSession(ctx, id)
}

func TestQueuePrimaryReviewerSwitchInsideBeforeMerge(t *testing.T) {
	r, st, sessions, scm := autoMergeFixture(t)
	sessions.task.WorkQueueOwned = true
	sessions.task.ReviewerHarness = domain.ReviewerDeepSeek
	st.item.Settings.Reviewer.Harness = domain.ReviewerDeepSeek
	st.reviews[0].Harness = domain.ReviewerDeepSeek
	store := &switchDuringReviews{mergeStore: st}
	r.Store = store
	// Arm the change only after provider refresh starts, so it occurs
	// inside BeforeMerge, after that guard has already read the lead.
	scm.beforeRead = func() {
		store.switchPrimary = func() { sessions.task.ReviewerHarness = domain.ReviewerCodex }
	}
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || sessions.task.ReviewerHarness != domain.ReviewerCodex || scm.merges != 0 {
		t.Fatalf("reviewer=%s merge calls=%d err=%v", sessions.task.ReviewerHarness, scm.merges, err)
	}
}

func TestQueuePrimaryReviewerRetryBudget(t *testing.T) {
	ctx := t.Context()
	st, lead, now := deliveryStore(t)
	pr := domain.PullRequest{URL: "pr", Number: 1, SessionID: lead.ID, HeadSHA: "head", UpdatedAt: now, ObservedAt: now}
	if err := st.WriteSCMObservation(ctx, pr, nil, nil, nil, nil, ports.ReviewWritePreserve); err != nil {
		t.Fatal(err)
	}
	for _, h := range []domain.ReviewerHarness{domain.ReviewerDeepSeek, domain.ReviewerCodex} {
		if err := st.UpsertReview(ctx, domain.Review{ID: string(h), SessionID: lead.ID, ProjectID: "p", Harness: h, PRURL: pr.URL, CreatedAt: now, UpdatedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	for n, h := range []domain.ReviewerHarness{domain.ReviewerDeepSeek, domain.ReviewerDeepSeek, domain.ReviewerCodex} {
		if err := st.InsertReviewRun(ctx, domain.ReviewRun{
			ID: []string{"old1", "old2", "current"}[n], ReviewID: string(h), SessionID: lead.ID, Harness: h, PRURL: pr.URL, TargetSHA: pr.HeadSHA,
			Status: domain.ReviewRunFailed, TriggerSource: domain.ReviewTriggerAuto, CreatedAt: now.Add(time.Duration(n) * time.Second),
		}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := st.ListReviewRunsBySession(ctx, lead.ID)
	if err != nil || !autoreview.PlanReview([]domain.PullRequest{pr}, all, domain.ReviewerCodex).ShouldTrigger() {
		t.Fatal(all, err)
	}
	single, err := st.ListCurrentHeadReviewRunsForSession(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := st.ListCurrentHeadReviewRunsForSessions(ctx, []domain.SessionID{lead.ID})
	if err != nil {
		t.Fatal(err)
	}
	lead.WorkQueueOwned, lead.ReviewerHarness = true, domain.ReviewerCodex
	item := domain.WorkQueueItem{Settings: domain.WorkQueueSettings{AutoReview: true, Reviewer: domain.ReviewerConfig{Harness: domain.ReviewerDeepSeek}}}
	task := domain.Session{SessionRecord: lead, PRs: []domain.PRFacts{{URL: pr.URL, HeadSHA: pr.HeadSHA}}}
	for name, runs := range map[string][]domain.CurrentHeadReviewRun{"single": single, "batch": batch[lead.ID]} {
		counts := map[domain.ReviewerHarness]int{}
		for _, r := range runs {
			counts[r.Harness] = r.FailedAutoRuns
		}
		progress := PlanSupervision(task).WithReviews(item, task, runs).WithFeedback("").Result
		if counts[domain.ReviewerDeepSeek] != 2 || counts[domain.ReviewerCodex] != 1 || progress.State != "waiting" {
			t.Errorf("%s counts=%v progress=%+v", name, counts, progress)
		}
	}
}

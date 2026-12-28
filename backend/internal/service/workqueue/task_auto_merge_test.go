package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	reviewcore "github.com/aoagents/agent-orchestrator/backend/internal/review"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
)

type directMergeStore struct {
	readyStore
	policy        domain.TaskAutoMerge
	rec           domain.SessionRecord
	pr            domain.PullRequest
	interrupted   bool
	state, reason string
	observed      chan struct{}
	comments      []domain.PullRequestComment
	projectConfig domain.ProjectConfig
	projectErr    error
}

func (s *directMergeStore) TaskAutoMerge(context.Context, domain.SessionID) (domain.TaskAutoMerge, error) {
	return s.policy, nil
}
func (s *directMergeStore) SetTaskAutoMerge(context.Context, domain.SessionID, bool, int64) (domain.TaskAutoMerge, error) {
	panic("unexpected edit")
}
func (s *directMergeStore) ListTaskAutoMerge(context.Context) ([]domain.TaskAutoMerge, error) {
	if !s.policy.Enabled {
		return nil, nil
	}
	return []domain.TaskAutoMerge{s.policy}, nil
}
func (s *directMergeStore) ObserveTaskAutoMerge(_ context.Context, p domain.TaskAutoMerge, state, reason string) error {
	if p.Revision == s.policy.Revision && s.policy.Enabled {
		s.state, s.reason = state, reason
		if s.observed != nil {
			select {
			case s.observed <- struct{}{}:
			default:
			}
		}
	}
	return nil
}
func (s *directMergeStore) GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error) {
	return s.rec, true, nil
}
func (s *directMergeStore) GetProject(_ context.Context, id string) (domain.ProjectRecord, bool, error) {
	return domain.ProjectRecord{ID: "p", Config: s.projectConfig}, id != "", s.projectErr
}
func (s *directMergeStore) WithPRFeedbackSnapshot(ctx context.Context, read func(context.Context) error) error {
	return read(ctx)
}

func (s *directMergeStore) GetPR(context.Context, string) (domain.PullRequest, bool, error) {
	return s.pr, true, nil
}
func (s *directMergeStore) ListInterruptedSessions(context.Context, []domain.SessionID) (map[domain.SessionID]bool, error) {
	return map[domain.SessionID]bool{"lead": s.interrupted}, nil
}
func (s *directMergeStore) ListTaskAutoMergeWork(context.Context, domain.SessionID) ([]domain.CoordinationWork, error) {
	return s.requests, nil
}
func (s *directMergeStore) ListPRComments(context.Context, string) ([]domain.PullRequestComment, error) {
	return s.comments, nil
}
func (s *directMergeStore) ListPRReviews(context.Context, string) ([]domain.PullRequestReview, error) {
	return nil, nil
}

type directMerger struct {
	before         func()
	calls          int
	task           *readySessions
	reject         error
	afterAdmission error
}

func (m *directMerger) Merge(ctx context.Context, r prsvc.MergeRequest) (prsvc.MergeResult, error) {
	if m.before != nil {
		m.before()
	}
	if m.reject != nil {
		return prsvc.MergeResult{}, m.reject
	}
	if err := r.BeforeMerge(ctx); err != nil {
		return prsvc.MergeResult{}, err
	}
	if r.ExpectedHeadSHA != "head" || !r.AllowNoChecks {
		panic("missing guarded request")
	}
	m.calls++
	if m.afterAdmission != nil {
		return prsvc.MergeResult{}, m.afterAdmission
	}
	for n := range m.task.task.PRs {
		if m.task.task.PRs[n].URL == r.PRURL {
			m.task.task.PRs[n].Merged = true
		}
	}
	return prsvc.MergeResult{}, nil
}
func directFixture() (*TaskMergeService, *directMergeStore, *readySessions, *directMerger) {
	rec := domain.SessionRecord{ID: "lead", ProjectID: "p", Kind: domain.KindWorker, AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerCodex, Mode: domain.SessionModeTUI}
	sessions := &readySessions{task: domain.Session{SessionRecord: rec, StatusReadiness: "ready", KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: "pr", Number: 1, HeadSHA: "head"}}}}
	st := &directMergeStore{policy: domain.TaskAutoMerge{TaskID: "lead", Enabled: true, Revision: 1, Owner: "task"}, rec: rec, pr: domain.PullRequest{URL: "pr", SessionID: "lead", HeadSHA: "head"}, readyStore: readyStore{settled: true, agents: []domain.SessionRecord{rec}, reviews: []domain.CurrentHeadReviewRun{{PRURL: "pr", TargetSHA: "head", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved}}}}
	merger := &directMerger{task: sessions}
	reviews := reviewsvc.New(reviewcore.New(reviewcore.Deps{Sessions: st, Projects: st}), nil)
	svc := &TaskMergeService{Store: st, Runtime: SessionRuntime{Store: st, Sessions: sessions, Reviews: reviews, Merger: merger, FeedbackReady: func(context.Context, domain.SessionID, string) (bool, error) { return true, nil }}}
	return svc, st, sessions, merger
}

func TestDirectAutoMergeInheritedReviewer(t *testing.T) {
	for _, tc := range []struct {
		name     string
		worker   domain.AgentHarness
		config   domain.ProjectConfig
		override domain.ReviewerHarness
		approved domain.ReviewerHarness
		merge    bool
	}{
		{name: "project reviewer", worker: domain.HarnessClaudeCode, config: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}, approved: domain.ReviewerCodex, merge: true},
		{name: "project default worker", worker: domain.HarnessClaudeCode, config: domain.ProjectConfig{Worker: domain.RoleOverride{Harness: domain.HarnessCodex}}, approved: domain.ReviewerCodex, merge: true},
		{name: "task worker fallback", worker: domain.HarnessCodex, approved: domain.ReviewerCodex, merge: true},
		{name: "unsupported worker fallback", worker: "unknown", approved: domain.ReviewerClaudeCode, merge: true},
		{name: "explicit task reviewer", worker: domain.HarnessCodex, config: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}}, override: domain.ReviewerClaudeCode, approved: domain.ReviewerClaudeCode, merge: true},
		{name: "different reviewer approval", worker: domain.HarnessCodex, config: domain.ProjectConfig{Reviewers: []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}}, approved: domain.ReviewerCodex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, st, sessions, merger := directFixture()
			st.rec.Harness, st.rec.ReviewerHarness = tc.worker, tc.override
			sessions.task.SessionRecord = st.rec
			st.projectConfig = tc.config
			st.reviews[0].Harness = tc.approved
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if (merger.calls == 1) != tc.merge || (st.state == "merged") != tc.merge {
				t.Fatalf("merges=%d state=%s reason=%s; want merge=%v", merger.calls, st.state, st.reason, tc.merge)
			}
		})
	}
}

type mergeReviewerSettings struct {
	reviewsvc.Manager
	settings domain.TaskReviewerSettings
	err      error
}

func (s mergeReviewerSettings) TaskReviewerSettings(context.Context, domain.SessionID) (domain.TaskReviewerSettings, error) {
	return s.settings, s.err
}

func TestDirectAutoMergeRequiresResolvedReviewer(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reviewers []domain.TaskReviewer
		err       error
	}{
		{name: "settings read failed", err: errors.New("settings unavailable")},
		{name: "empty roster"},
		{name: "empty primary", reviewers: []domain.TaskReviewer{{ID: "primary"}}},
		{name: "disabled primary", reviewers: []domain.TaskReviewer{{ID: "primary", Harness: domain.ReviewerCodex, Disabled: true}}},
		{name: "saved primary differs from session", reviewers: []domain.TaskReviewer{{ID: "primary", Harness: domain.ReviewerClaudeCode}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, st, _, merger := directFixture()
			svc.Runtime.Reviews = mergeReviewerSettings{settings: domain.TaskReviewerSettings{Reviewers: tc.reviewers}, err: tc.err}
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if merger.calls != 0 || st.state == "merged" {
				t.Fatal("merged without approval from the resolved primary reviewer")
			}
		})
	}
}

func TestDirectAutoMergeGuardsAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*TaskMergeService, *directMergeStore, *readySessions, *directMerger)
	}{
		{"review settings unavailable", func(v *TaskMergeService, _ *directMergeStore, _ *readySessions, _ *directMerger) {
			v.Runtime.Reviews = nil
		}},
		{"inherited reviewer changes during refresh", func(_ *TaskMergeService, s *directMergeStore, sessions *readySessions, m *directMerger) {
			s.rec.ReviewerHarness = ""
			sessions.task.ReviewerHarness = ""
			s.projectConfig.Reviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}}
			m.before = func() { s.projectConfig.Reviewers[0].Harness = domain.ReviewerClaudeCode }
		}},
		{"reviewer resolution fails during refresh", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, m *directMerger) {
			m.before = func() { s.projectErr = errors.New("project unavailable") }
		}},
		{"planning with stale enabled policy", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.rec.TaskType = domain.TaskPlanning
		}},
		{"review-only with stale enabled policy", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.rec.TaskType = domain.TaskPRReview
		}},
		{"opted out", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.policy.Enabled = false
		}},
		{"queue owns policy", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.policy.Owner = "queue"
		}},
		{"stopped", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.interrupted = true
		}},
		{"locked", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.rec.TaskAgentLocked = true
		}},
		{"archived", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.rec.TaskAgentArchived = true
		}},
		{"terminated", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.rec.IsTerminated = true
		}},
		{"group budget reached during provider refresh", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, m *directMerger) {
			m.before = func() { s.rec.TaskCostLimitReached = true }
		}},
		{"cost hold", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.rec.TaskCostLimitReached = true
		}},
		{"checkpoint pause", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) { s.paused = true }},
		{"actionable feedback", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.comments = []domain.PullRequestComment{{ID: "finding", Body: "required fix", File: "file.go", Line: 10, AutoInjectReview: true}}
		}},
		{"feedback delivery off", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.comments = []domain.PullRequestComment{{ID: "finding", Body: "required fix", File: "file.go", Line: 10}}
		}},
		{"stale review", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) { s.reviews = nil }},
		{"changes requested", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.reviews[0].Verdict = domain.VerdictChangesRequested
		}},
		{"running reviewer", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.reviews[0].Status = domain.ReviewRunRunning
		}},
		{"snapshot became partial after publication check", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.pr.ReviewPartial = true
		}},
		{"incomplete feedback", func(v *TaskMergeService, _ *directMergeStore, _ *readySessions, _ *directMerger) {
			v.Runtime.FeedbackReady = func(context.Context, domain.SessionID, string) (bool, error) { return false, nil }
		}},
		{"active agent", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.agents = append(s.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", Activity: domain.Activity{State: domain.ActivityActive}})
		}},
		{"active request", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.requests = []domain.CoordinationWork{{Phase: "running"}}
		}},
		{"pending callback", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.requests = []domain.CoordinationWork{{Phase: "finished", WakeState: "pending"}}
		}},
		{"unknown delivery", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.requests = []domain.CoordinationWork{{Phase: "finished", Outcome: "delivery_unknown"}}
		}},
		{"disable during refresh", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, m *directMerger) {
			m.before = func() { s.policy.Enabled = false; s.policy.Revision++ }
		}},
		{"ownership changes during refresh", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, m *directMerger) {
			m.before = func() { s.pr.SessionID = "other" }
		}},
		{"new commit during refresh", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, m *directMerger) {
			m.before = func() { s.pr.HeadSHA = "new" }
		}},
		{"stop during readiness", func(v *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			v.Runtime.FeedbackReady = func(context.Context, domain.SessionID, string) (bool, error) { s.interrupted = true; return true, nil }
		}},
		{"unverified runtime", func(_ *TaskMergeService, _ *directMergeStore, s *readySessions, _ *directMerger) {
			s.task.StatusReadiness = "checking"
		}},
		{"locked child", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, _ *directMerger) {
			s.agents = append(s.agents, domain.SessionRecord{ID: "child", TaskParentID: "lead", TaskAgentLocked: true})
		}},
		{"stop during refresh", func(_ *TaskMergeService, s *directMergeStore, _ *readySessions, m *directMerger) {
			m.before = func() { s.interrupted = true }
		}},
		{"checks pending", func(_ *TaskMergeService, _ *directMergeStore, _ *readySessions, m *directMerger) {
			m.reject = prsvc.ErrPRPreconditions
		}},
		{"stack parent open", func(_ *TaskMergeService, _ *directMergeStore, _ *readySessions, m *directMerger) {
			m.reject = prsvc.ErrPRStacked
		}},
		{"provider failure", func(_ *TaskMergeService, _ *directMergeStore, _ *readySessions, m *directMerger) {
			m.reject = errors.New("unavailable")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, st, sessions, m := directFixture()
			tc.change(svc, st, sessions, m)
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if m.calls != 0 {
				t.Fatal("unsafe merge")
			}
			// A new daemon service has no remembered approval or retry identity.
			fresh, restored, _, next := directFixture()
			fresh.Store = restored
			if err := fresh.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if next.calls != 1 || restored.state != "merged" {
				t.Fatalf("eligible task did not merge: %d %s", next.calls, restored.reason)
			}
		})
	}
}
func TestDirectAutoMergeRepeatedReconciliationAndFuturePR(t *testing.T) {
	svc, st, sessions, m := directFixture()
	for n := 0; n < 3; n++ {
		restarted := &TaskMergeService{Store: st, Runtime: svc.Runtime}
		if err := restarted.exerciseMergeGuards(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if m.calls != 1 || st.state != "merged" {
		t.Fatalf("merges=%d state=%s", m.calls, st.state)
	}
	sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "later-pr", Number: 2, HeadSHA: "head"})
	st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{PRURL: "later-pr", TargetSHA: "head", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved})
	if err := svc.exerciseMergeGuards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.calls != 2 {
		t.Fatal("saved opt-in did not cover later PR")
	}
}

func TestDirectAutoMergeMultiplePRs(t *testing.T) {
	svc, st, sessions, m := directFixture()
	sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "second-pr", Number: 2, HeadSHA: "head"})
	st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{PRURL: "second-pr", TargetSHA: "head", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved})
	if err := svc.exerciseMergeGuards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.calls != 2 || st.state != "merged" {
		t.Fatalf("merges=%d state=%s reason=%s", m.calls, st.state, st.reason)
	}
}

func TestDirectAutoMergeStartupOnlyProjectsStatus(t *testing.T) {
	svc, st, _, m := directFixture()
	st.observed = make(chan struct{}, 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := svc.Start(ctx)
	select {
	case <-st.observed:
	case <-time.After(5 * time.Second):
		t.Fatal("startup did not reconcile persisted opt-in")
	}
	cancel()
	<-done
	if m.calls != 0 || st.state != "blocked" {
		t.Fatal(m.calls, st.state)
	}
}

func TestDirectAutoMergeStandaloneTask(t *testing.T) {
	svc, st, sessions, m := directFixture()
	st.rec.ProjectID = ""
	sessions.task.ProjectID = ""
	if err := svc.exerciseMergeGuards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.calls != 1 || st.state != "merged" {
		t.Fatal(m.calls, st.reason)
	}
}

func TestDirectAutoMergePreservesMergedStatusAfterExecutionCloses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close func(*directMergeStore)
	}{
		{"on hold", func(st *directMergeStore) { st.rec.TaskLifecycle = domain.TaskOnHold }},
		{"completed", func(st *directMergeStore) { st.rec.TaskLifecycle = domain.TaskCompleted }},
		{"archived", func(st *directMergeStore) { st.rec.TaskLifecycle = domain.TaskArchived }},
		{"terminated on merge", func(st *directMergeStore) { st.rec.IsTerminated = true }},
		{"terminal stopped", func(st *directMergeStore) { st.rec.Activity.State = domain.ActivityExited }},
		{"chat interrupted", func(st *directMergeStore) { st.interrupted = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, st, sessions, merger := directFixture()
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if st.state != "merged" || merger.calls != 1 {
				t.Fatalf("initial merge: %s calls=%d", st.reason, merger.calls)
			}
			original := st.rec
			tc.close(st)
			sessions.task.SessionRecord = st.rec
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if st.state != "merged" || merger.calls != 1 {
				t.Fatalf("closed task lost merged outcome: state=%s reason=%s calls=%d", st.state, st.reason, merger.calls)
			}
			// Retired runtime/review readiness is no longer needed to report the
			// provider-confirmed outcome. Reconciliation must not launch more work.
			sessions.task.StatusReadiness = "unavailable"
			feedback := svc.Runtime.FeedbackReady
			svc.Runtime.FeedbackReady = nil
			for n := 0; n < 2; n++ {
				restarted := &TaskMergeService{Store: st, Runtime: svc.Runtime}
				if err := restarted.exerciseMergeGuards(t.Context()); err != nil {
					t.Fatal(err)
				}
				if st.state != "merged" || merger.calls != 1 {
					t.Fatalf("lost merged status after %s: %s state=%s calls=%d", tc.name, st.reason, st.state, merger.calls)
				}
			}
			svc.Runtime.FeedbackReady = feedback
			sessions.task.StatusReadiness = "ready"
			sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "followup", Number: 2, HeadSHA: "head"})
			st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{PRURL: "followup", TargetSHA: "head", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved})
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if st.state != "blocked" || merger.calls != 1 {
				t.Fatalf("new PR bypassed closed execution: %s calls=%d", st.reason, merger.calls)
			}
			st.rec, st.interrupted = original, false
			sessions.task.SessionRecord = original
			if err := svc.exerciseMergeGuards(t.Context()); err != nil {
				t.Fatal(err)
			}
			if st.state != "merged" || merger.calls != 2 {
				t.Fatalf("resumed follow-up did not merge: %s calls=%d", st.reason, merger.calls)
			}
		})
	}
}

func TestDirectAutoMergeMergedObservationRespectsPolicyAndTrackedPRs(t *testing.T) {
	for _, state := range []string{"disabled", "queue", "revision", "no tracked PRs"} {
		t.Run(state, func(t *testing.T) {
			svc, st, sessions, merger := directFixture()
			sessions.task.PRs[0].Merged = true
			policy := st.policy
			switch state {
			case "disabled":
				st.policy.Enabled = false
			case "queue":
				st.policy.Owner = "queue"
			case "revision":
				st.policy.Revision++
			case "no tracked PRs":
				sessions.task.PRs = nil
			}
			observed, reason, err := svc.exerciseTaskGuards(t.Context(), policy)
			if err != nil {
				t.Fatal(err)
			}
			if observed == "merged" || merger.calls != 0 {
				t.Fatalf("invalid merged observation: %s %s calls=%d", observed, reason, merger.calls)
			}
		})
	}
}

// Each readiness pass reads feedback first. Advance the PR only on the
// separate GetPR at the final guard, after both passes have succeeded.
type finalGuardStore struct {
	*directMergeStore
	readingFeedback bool
}

func (s *finalGuardStore) GetPR(ctx context.Context, url string) (domain.PullRequest, bool, error) {
	pr, found, err := s.directMergeStore.GetPR(ctx, url)
	if !s.readingFeedback {
		pr.HeadSHA = "new-head"
	}
	s.readingFeedback = false
	return pr, found, err
}

// A final guard failure remains pending and retryable without reaching the provider.
func TestDirectAutoMergeFinalGuardPreservesPendingReason(t *testing.T) {
	svc, st, _, merger := directFixture()
	late := &finalGuardStore{directMergeStore: st}
	svc.Runtime.Store = late
	svc.Runtime.FeedbackReady = func(context.Context, domain.SessionID, string) (bool, error) {
		late.readingFeedback = true
		return true, nil
	}
	_, _, err := svc.exerciseTaskGuards(t.Context(), st.policy)
	if !errors.Is(err, prsvc.ErrPRHeadChanged) {
		t.Fatalf("final guard error lost: %v", err)
	}
	if err := svc.exerciseMergeGuards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st.state != "pending" || st.reason != prsvc.ErrPRHeadChanged.Error() || merger.calls != 0 {
		t.Fatalf("state=%q reason=%q merges=%d", st.state, st.reason, merger.calls)
	}
	svc.Runtime.Store = st
	if err := svc.exerciseMergeGuards(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st.state != "merged" || merger.calls != 1 {
		t.Fatalf("retry: state=%q reason=%q merges=%d", st.state, st.reason, merger.calls)
	}
}

func TestImplementationMergeOne(t *testing.T) {
	for _, name := range []string{"ok", "revoke", "replace", "QA withdrawn", "hold", "stop", "alias", "retarget", "stale approval", "closed sibling", "feedback partial", "runtime unknown", "budget"} {
		t.Run(name, func(t *testing.T) {
			svc, st, sessions, m := directFixture()
			st.pr.Number = 1
			item := domain.WorkQueueItem{LeadSessionID: "lead", Revision: st.policy.Revision, Settings: domain.WorkQueueSettings{AutoMerge: true}}
			d, err := svc.Runtime.Delivery(t.Context(), item)
			if err != nil || len(d.Targets) != 1 {
				t.Fatal(d, err)
			}
			allowed := true
			m.before = func() {
				switch name {
				case "revoke":
					st.policy.Enabled = false
				case "replace":
					st.pr.HeadSHA = "B"
				case "QA withdrawn":
					allowed = false
				case "hold":
					st.rec.TaskLifecycle = domain.TaskOnHold
				case "stop":
					st.interrupted = true
				case "alias":
					st.pr.URL = "different"
				case "retarget":
					st.pr.TargetBranch = "different"
				case "stale approval":
					st.reviews[0].TargetSHA = "stale"
				case "closed sibling":
					sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "other", Closed: true})
				case "feedback partial":
					st.pr.ReviewPartial = true
				case "runtime unknown":
					sessions.task.StatusReadiness = "checking"
				case "budget":
					sessions.task.TaskCostLimitReached = true
				}
			}
			target := d.Targets[0].Eligibility
			target.PRURL, target.HeadSHA = "pr", "head"
			err = svc.MergeOne(t.Context(), item, 0, target, func(context.Context) error {
				if !allowed {
					return domain.ErrTaskChanged
				}
				return nil
			})
			if (err == nil) != (name == "ok") || (m.calls == 1) != (name == "ok") {
				t.Fatal(m.calls, err)
			}
		})
	}
}

type guardedQueue struct {
	*directMergeStore
	q       domain.ProjectWorkQueue
	item    domain.WorkQueueItem
	blocked bool
}

func (q *guardedQueue) GetWorkQueue(context.Context, domain.ProjectID) (domain.ProjectWorkQueue, bool, error) {
	return q.q, true, nil
}
func (q *guardedQueue) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	return q.item, true, nil
}
func (q *guardedQueue) QueueBudgetBlocked(context.Context, string) (bool, error) {
	return q.blocked, nil
}

func TestImplementationQueueMergeOne(t *testing.T) {
	for _, name := range []string{"ok", "generation", "revision", "budget", "cancel", "disable", "cycle", "reviewer"} {
		t.Run(name, func(t *testing.T) {
			svc, st, _, m := directFixture()
			st.pr.Number = 1
			item := domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead", Revision: 1, State: "in_progress", Phase: "running", Settings: domain.WorkQueueSettings{AutoMerge: true}}
			store := &guardedQueue{directMergeStore: st, item: item, q: domain.ProjectWorkQueue{Running: true, Generation: 1}}
			svc.Runtime.Store = store
			d, err := svc.Runtime.Delivery(t.Context(), item)
			if err != nil || len(d.Targets) != 1 {
				t.Fatal(d, err)
			}
			target := d.Targets[0].Eligibility
			target.PRURL, target.HeadSHA = "pr", "head"
			m.before = func() {
				switch name {
				case "generation":
					store.q.Generation++
				case "revision":
					store.item.Revision++
				case "budget":
					store.blocked = true
				case "cancel":
					store.item.CancelRequested = true
				case "disable":
					store.item.Settings.AutoMerge = false
				case "cycle":
					store.item.PRCycle++
				}
			}
			authorizations := 0
			err = svc.MergeOne(t.Context(), item, 1, target, func(context.Context) error {
				authorizations++
				if name == "reviewer" && authorizations == 2 {
					st.rec.ReviewerHarness = domain.ReviewerDeepSeek
				}
				return nil
			})
			if name == "reviewer" && authorizations != 2 {
				t.Fatal("did not reach final authorization")
			}
			if (err == nil) != (name == "ok") || (m.calls == 1) != (name == "ok") {
				t.Fatal(err, m.calls, d)
			}
		})
	}
}

func TestImplementationMergeRefusalOrLostResponse(t *testing.T) {
	svc, st, _, merger := directFixture()
	st.pr.Number = 1
	item := domain.WorkQueueItem{LeadSessionID: "lead", Revision: st.policy.Revision, Settings: domain.WorkQueueSettings{AutoMerge: true}}
	d, err := svc.Runtime.Delivery(t.Context(), item)
	if err != nil {
		t.Fatal(err)
	}
	target := d.Targets[0].Eligibility
	target.PRURL, target.HeadSHA = "pr", "head"
	merge := func() error {
		return svc.MergeOne(t.Context(), item, 0, target, func(context.Context) error { return nil })
	}
	merger.reject = prsvc.ErrPRStacked
	if err := merge(); !errors.Is(err, ErrMergeNotSubmitted) || !errors.Is(err, prsvc.ErrPRStacked) || merger.calls != 0 {
		t.Fatal(err, merger.calls)
	}
	merger.reject = nil
	for i, outcome := range []error{prsvc.ErrPRHeadChanged, prsvc.ErrPRNotMergeable, context.DeadlineExceeded, context.Canceled, errors.New("response lost")} {
		merger.afterAdmission = outcome
		if err := merge(); !errors.Is(err, outcome) || errors.Is(err, ErrMergeNotSubmitted) || merger.calls != i+1 {
			t.Fatal(err, merger.calls)
		}
	}
}

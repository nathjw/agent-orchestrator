package workqueue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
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
	return domain.ProjectRecord{ID: "p"}, id != "", nil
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
	before func()
	calls  int
	task   *readySessions
	reject error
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
	st := &directMergeStore{policy: domain.TaskAutoMerge{TaskID: "lead", Enabled: true, Revision: 1, Owner: "task"}, rec: rec, pr: domain.PullRequest{URL: "pr", SessionID: "lead", HeadSHA: "head"}, readyStore: readyStore{settled: true, agents: []domain.SessionRecord{rec}, reviews: []domain.CurrentHeadReviewRun{{PRURL: "pr", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved}}}}
	merger := &directMerger{task: sessions}
	svc := &TaskMergeService{Store: st, Runtime: SessionRuntime{Store: st, Sessions: sessions, Merger: merger, FeedbackReady: func(context.Context, domain.SessionID, string) (bool, error) { return true, nil }}}
	return svc, st, sessions, merger
}
func TestDirectAutoMergeGuardsAndRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*TaskMergeService, *directMergeStore, *readySessions, *directMerger)
	}{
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
			if err := svc.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			if m.calls != 0 {
				t.Fatal("unsafe merge")
			}
			// A new daemon service has no remembered approval or retry identity.
			fresh, restored, _, next := directFixture()
			fresh.Store = restored
			if err := fresh.Reconcile(t.Context()); err != nil {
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
		if err := restarted.Reconcile(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if m.calls != 1 || st.state != "merged" {
		t.Fatalf("merges=%d state=%s", m.calls, st.state)
	}
	sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "later-pr", Number: 2, HeadSHA: "head"})
	st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{PRURL: "later-pr", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved})
	if err := svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.calls != 2 {
		t.Fatal("saved opt-in did not cover later PR")
	}
}

func TestDirectAutoMergeMultiplePRs(t *testing.T) {
	svc, st, sessions, m := directFixture()
	sessions.task.PRs = append(sessions.task.PRs, domain.PRFacts{URL: "second-pr", Number: 2, HeadSHA: "head"})
	st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{PRURL: "second-pr", Harness: domain.ReviewerCodex, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved})
	if err := svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.calls != 2 || st.state != "merged" {
		t.Fatalf("merges=%d state=%s reason=%s", m.calls, st.state, st.reason)
	}
}

func TestDirectAutoMergeStartsWithoutWorkerContinuation(t *testing.T) {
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
	if m.calls != 1 || st.state != "merged" {
		t.Fatal(m.calls, st.state)
	}
}

func TestDirectAutoMergeStandaloneTask(t *testing.T) {
	svc, st, sessions, m := directFixture()
	st.rec.ProjectID = ""
	sessions.task.ProjectID = ""
	if err := svc.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if m.calls != 1 || st.state != "merged" {
		t.Fatal(m.calls, st.reason)
	}
}

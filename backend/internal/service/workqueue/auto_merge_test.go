package workqueue

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	prsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/pr"
)

type mergeStore struct {
	sessions *readySessions
	readyStore
	queue    domain.ProjectWorkQueue
	item     domain.WorkQueueItem
	prs      map[string]domain.PullRequest
	archived bool
}

func (s *mergeStore) GetSession(_ context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	return s.sessions.task.SessionRecord, id == s.sessions.task.ID, nil
}
func (s *mergeStore) GetProject(context.Context, string) (domain.ProjectRecord, bool, error) {
	p := domain.ProjectRecord{ID: "p"}
	if s.archived {
		p.ArchivedAt = time.Now()
	}
	return p, true, nil
}
func (s *mergeStore) GetWorkQueue(context.Context, domain.ProjectID) (domain.ProjectWorkQueue, bool, error) {
	return s.queue, true, nil
}
func (s *mergeStore) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	return s.item, true, nil
}
func (s *mergeStore) GetPR(_ context.Context, url string) (domain.PullRequest, bool, error) {
	p, ok := s.prs[url]
	return p, ok, nil
}

type queueSCM struct {
	headFacts     ports.SCMHeadChecks
	headErr       error
	remoteMerged  map[string]bool
	adjust        func(*ports.SCMObservation)
	review        ports.SCMReviewObservation
	store         *mergeStore
	sessions      *readySessions
	beforeRead    func()
	reads, merges int
	confirm       bool
	failNumber    int
	advanced      bool
}

func (s *queueSCM) FetchPullRequests(_ context.Context, refs []ports.SCMPRRef) ([]ports.SCMObservation, error) {
	s.reads++
	p := s.store.prs[refs[0].URL]
	head := p.HeadSHA
	if s.advanced {
		head = strings.Repeat("b", 40)
	}
	obs := ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: p.URL, Number: p.Number, HeadSHA: head, Merged: p.Merged || s.remoteMerged[p.URL]}, CI: ports.SCMCIObservation{HeadSHA: head, Summary: string(domain.CIPassing)}, Mergeability: ports.SCMMergeabilityObservation{State: string(domain.MergeMergeable)}}
	if s.adjust != nil {
		s.adjust(&obs)
	}
	return []ports.SCMObservation{obs}, nil
}
func (s *queueSCM) FetchReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	if s.beforeRead != nil {
		s.beforeRead()
	}
	return s.review, nil
}
func (s *queueSCM) HeadChecks(context.Context, ports.SCMRepo, string) (ports.SCMHeadChecks, error) {
	return s.headFacts, s.headErr
}

func (s *queueSCM) MergePullRequest(_ context.Context, req ports.SCMMergeRequest) (ports.SCMMergeResult, error) {
	if req.ExpectedHeadSHA != strings.Repeat("a", 40) || req.Method != ports.SCMMergeSquash {
		return ports.SCMMergeResult{}, errors.New("wrong head or merge method")
	}
	s.merges++
	if req.PR.Number == s.failNumber {
		return ports.SCMMergeResult{}, errors.New("provider denied merge")
	}
	s.remoteMerged[req.PR.URL] = true
	if s.confirm {
		for j, p := range s.sessions.task.PRs {
			if p.URL == req.PR.URL {
				s.sessions.task.PRs[j].Merged = true
			}
		}
		p := s.store.prs[req.PR.URL]
		p.Merged = true
		s.store.prs[req.PR.URL] = p
	}
	return ports.SCMMergeResult{MergeCommitSHA: "merged"}, nil
}
func autoMergeFixture(t *testing.T) (SessionRuntime, *mergeStore, *readySessions, *queueSCM) {
	t.Helper()
	url := "https://github.com/example/repo/pull/1"
	sessions := &readySessions{task: domain.Session{SessionRecord: domain.SessionRecord{ID: "lead", AutoReviewEnabled: true, ReviewerHarness: domain.ReviewerClaudeCode}, KanbanColumn: domain.KanbanReady, PRs: []domain.PRFacts{{URL: url, Number: 1, HeadSHA: strings.Repeat("a", 40)}}}}
	store := &mergeStore{readyStore: readyStore{requests: []domain.CoordinationWork{{ID: "work", Phase: "finished", Outcome: "completed", WakeState: "accepted"}}, agents: []domain.SessionRecord{{ID: "lead", Mode: domain.SessionModeTUI}}, reviews: []domain.CurrentHeadReviewRun{{PRURL: url, TargetSHA: sessions.task.PRs[0].HeadSHA, Harness: domain.ReviewerClaudeCode, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved}}, settled: true}, queue: domain.ProjectWorkQueue{ProjectID: "p", Running: true, Generation: 7}, item: domain.WorkQueueItem{ID: "item", ProjectID: "p", LeadSessionID: "lead", State: "in_progress", Phase: "running", Revision: 2, Settings: domain.WorkQueueSettings{AutoMerge: true, AutoReview: true, Reviewer: domain.ReviewerConfig{Harness: domain.ReviewerClaudeCode}}}, prs: map[string]domain.PullRequest{url: {URL: url, Number: 1, SessionID: "lead", HeadSHA: strings.Repeat("a", 40), Provider: "github", Host: "github.com", Repo: "example/repo"}}}
	store.sessions = sessions
	sessions.task.StatusReadiness = "ready"
	store.runtimeStore = &directMergeStore{}
	scm := &queueSCM{store: store, sessions: sessions, confirm: true, remoteMerged: map[string]bool{}}
	merger := prsvc.NewActionService(prsvc.ActionDeps{Store: store, Reader: scm, Merger: scm, HeadChecks: scm, Stacker: unstackedPR{}})
	return SessionRuntime{Store: store, Sessions: sessions, Merger: merger}, store, sessions, scm
}

func TestAutoMergeHoldsLaneUntilProviderConfirmedMerge(t *testing.T) {
	r, st, _, scm := autoMergeFixture(t)
	if ready, err := r.Ready(t.Context(), st.item); err != nil || ready {
		t.Fatal("ready-to-merge released automatic lane", ready, err)
	}
	scm.confirm = false
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil {
		t.Fatal(err)
	}
	if ready, err := r.Ready(t.Context(), st.item); err != nil || ready {
		t.Fatal("successful request without durable facts released lane", ready, err)
	}
	// A missing local write is not permission to repeat a remotely completed
	// mutation. Fresh provider facts hold the lane until the observer catches up.
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.merges != 1 {
		t.Fatal("repeated confirmed remote merge", scm.merges, err)
	}
	scm.sessions.task.PRs[0].Merged = true
	p := st.prs[scm.sessions.task.PRs[0].URL]
	p.Merged = true
	st.prs[p.URL] = p
	if ready, err := r.Ready(t.Context(), st.item); err != nil || !ready {
		t.Fatal("confirmed merge did not release lane", ready, err)
	}
	before := scm.merges
	restarted := r
	if err := restarted.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.merges != before {
		t.Fatal("replayed provider-confirmed merge", err)
	}
}

func TestAutoMergeDoesNotWaitForLaunchCompletionNotice(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*mergeStore)
		merge  bool
	}{
		{"cancelled launch after resume", func(*mergeStore) {}, true},
		{"completed launch", func(s *mergeStore) { s.requests[0].Outcome = "completed" }, true},
		{"notification dispatching", func(s *mergeStore) { s.requests[0].WakeState = "dispatching" }, true},
		{"launch still running", func(s *mergeStore) { s.requests[0].Phase = "running" }, false},
		{"uncertain launch", func(s *mergeStore) { s.requests[0].Outcome = "delivery_unknown" }, false},
		{"uncertain notification", func(s *mergeStore) { s.requests[0].WakeState = "delivery_unknown" }, false},
		{"different request", func(s *mergeStore) { s.requests[0].ID = "other-request" }, false},
		{"different caller", func(s *mergeStore) { s.requests[0].CallerSessionID = "child" }, false},
		{"different target", func(s *mergeStore) { s.requests[0].TargetSessionID = "child" }, false},
		{"different operation", func(s *mergeStore) { s.requests[0].Operation = "send" }, false},
		{"child callback pending", func(s *mergeStore) {
			s.requests = append(s.requests, domain.CoordinationWork{ID: "child-work", CallerSessionID: "lead", TargetSessionID: "child", Phase: "finished", Outcome: "completed", WakeState: "pending"})
		}, false},
		{"review changes requested", func(s *mergeStore) { s.reviews[0].Verdict = domain.VerdictChangesRequested }, false},
		{"checkpoint pause", func(s *mergeStore) { s.paused = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, st, _, scm := autoMergeFixture(t)
			st.item.OrchestratorID = "former-orchestrator"
			st.item.ResumeGeneration = st.queue.Generation
			st.agents = append(st.agents, domain.SessionRecord{ID: st.item.OrchestratorID, Kind: domain.KindOrchestrator, IsTerminated: true, Activity: domain.Activity{State: domain.ActivityExited}})
			st.requests = []domain.CoordinationWork{{
				ID: domain.WorkQueueLeadRequestID(st.item.ID), CallerSessionID: st.item.OrchestratorID,
				TargetSessionID: st.item.LeadSessionID, Operation: "spawn", Phase: "finished",
				Outcome: "cancelled", WakeState: "pending", ErrorMessage: "Caller stopped or became read-only before dispatch",
			}}
			tc.change(st)
			original := st.requests[0]
			// Recreate the runtime with retained facts, as after a daemon restart.
			restarted := SessionRuntime{Store: st, Sessions: r.Sessions, Merger: r.Merger}
			if ready, _ := restarted.Ready(t.Context(), st.item); ready {
				t.Fatal("unmerged PR released the lane")
			}
			err := restarted.exerciseQueueGuard(t.Context(), st.item, st.queue.Generation)
			if tc.merge {
				if err != nil || scm.merges != 1 {
					t.Fatalf("informational notification blocked approved PR: merges=%d err=%v", scm.merges, err)
				}
				if ready, err := restarted.Ready(t.Context(), st.item); err != nil || !ready {
					t.Fatalf("provider-confirmed merge did not release the lane: ready=%v err=%v", ready, err)
				}
			} else if scm.merges != 0 {
				t.Fatal("unfinished work or review fence allowed merge")
			}
			if got := st.requests[0]; got.ID != original.ID || got.Phase != original.Phase || got.Outcome != original.Outcome || got.WakeState != original.WakeState || got.CallerSessionID != original.CallerSessionID {
				t.Fatal("readiness rewrote the retained receipt", got)
			}
		})
	}
}

func TestAutoMergeFollowupRequiresItsOwnCurrentHeadReview(t *testing.T) {
	r, st, sessions, scm := autoMergeFixture(t)
	for cycle := 1; cycle <= 3; cycle++ {
		if cycle > 1 {
			previous := sessions.task.PRs[len(sessions.task.PRs)-1]
			previous.Merged = false
			previous.Number = cycle
			previous.URL = "https://github.com/example/repo/pull/" + strconv.Itoa(cycle)
			sessions.task.PRs = append(sessions.task.PRs, previous)
			st.prs[previous.URL] = domain.PullRequest{URL: previous.URL, Number: cycle, SessionID: "lead", HeadSHA: previous.HeadSHA, Provider: "github", Host: "github.com", Repo: "example/repo"}
			if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.merges != cycle-1 {
				t.Fatal("old PR approval authorized follow-up", scm.merges, err)
			}
			st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{PRURL: previous.URL, TargetSHA: previous.HeadSHA, Harness: domain.ReviewerClaudeCode, Status: domain.ReviewRunComplete, Verdict: domain.VerdictApproved})
		}
		if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.merges != cycle {
			t.Fatal("approved follow-up was not merged exactly once", scm.merges, err)
		}
		if ready, err := r.Ready(t.Context(), st.item); err != nil || !ready {
			t.Fatal("confirmed follow-up did not complete", ready, err)
		}
	}
}

func TestAutoMergeFencesAfterFreshSCMReads(t *testing.T) {
	for _, kind := range []string{"stop", "cancel", "epoch", "archive", "ownership", "head", "agent activity", "review changed", "group budget"} {
		t.Run(kind, func(t *testing.T) {
			r, st, _, scm := autoMergeFixture(t)
			scm.beforeRead = func() {
				switch kind {
				case "stop":
					st.queue.Running = false
				case "cancel":
					st.item.CancelRequested = true
				case "epoch":
					st.queue.Generation++
				case "archive":
					st.archived = true
				case "ownership":
					p := st.prs[scm.sessions.task.PRs[0].URL]
					p.SessionID = "other"
					st.prs[p.URL] = p
				case "head":
					p := st.prs[scm.sessions.task.PRs[0].URL]
					p.HeadSHA = strings.Repeat("c", 40)
					st.prs[p.URL] = p
				case "agent activity":
					st.agents[0].Activity.State = domain.ActivityActive
				case "group budget":
					scm.sessions.task.TaskCostLimitReached = true
				case "review changed":
					st.reviews[0].Verdict = domain.VerdictChangesRequested
				}
			}
			// Pass a value, as the scheduler does, so concurrent cancellation must be
			// discovered in the store after the provider's potentially slow reads.
			err := r.exerciseQueueGuard(t.Context(), st.item, 7)
			if scm.reads == 0 || scm.merges != 0 {
				t.Fatalf("reads=%d remote mutations=%d err=%v", scm.reads, scm.merges, err)
			}
			if kind == "stop" || kind == "cancel" || kind == "epoch" || kind == "archive" {
				if !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatalf("missing queue fence: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAutoMergeRequiresOptInAndSelectedReview(t *testing.T) {
	for _, kind := range []string{"off", "no review", "different review", "busy child", "running reviewer", "unreviewed head"} {
		t.Run(kind, func(t *testing.T) {
			r, st, _, scm := autoMergeFixture(t)
			switch kind {
			case "off":
				st.item.Settings.AutoMerge = false
			case "no review":
				st.reviews = nil
			case "different review":
				st.reviews[0].Harness = domain.ReviewerCodex
			case "busy child":
				st.requests[0].Phase = "running"
			case "running reviewer":
				st.reviews = append(st.reviews, domain.CurrentHeadReviewRun{Harness: domain.ReviewerCodex, Status: domain.ReviewRunRunning})
			case "unreviewed head":
				scm.advanced = true
			}
			if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.merges != 0 {
				t.Fatalf("unauthorized merge: count=%d err=%v", scm.merges, err)
			}
		})
	}
}

func TestAutoMergePartialMultiPRProgressIsNotReplayed(t *testing.T) {
	r, st, sessions, scm := autoMergeFixture(t)
	second := sessions.task.PRs[0]
	second.URL = "https://github.com/example/repo/pull/2"
	second.Number = 2
	sessions.task.PRs = append(sessions.task.PRs, second)
	pr := st.prs[sessions.task.PRs[0].URL]
	pr.URL = second.URL
	pr.Number = 2
	st.prs[pr.URL] = pr
	review := st.reviews[0]
	review.PRURL = second.URL
	st.reviews = append(st.reviews, review)
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil {
		t.Fatal(err)
	}
	scm.failNumber = 2
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err == nil {
		t.Fatal("provider failure was hidden")
	}
	if ready, err := r.Ready(t.Context(), st.item); err != nil || ready {
		t.Fatal("partial merge released lane", ready, err)
	}
	if !sessions.task.PRs[0].Merged || sessions.task.PRs[1].Merged {
		t.Fatal("lost partial progress")
	}
	scm.failNumber = 0
	if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil {
		t.Fatal(err)
	}
	if scm.merges != 3 {
		t.Fatal("already merged PR was replayed", scm.merges)
	}
	if ready, err := r.Ready(t.Context(), st.item); err != nil || !ready {
		t.Fatal(ready, err)
	}
}

func TestAutoMergeRetainsFreshProviderReadinessGuards(t *testing.T) {
	for _, kind := range []string{"CI pending", "draft", "conflict", "changes requested", "partial reviews"} {
		t.Run(kind, func(t *testing.T) {
			r, st, _, scm := autoMergeFixture(t)
			scm.adjust = func(o *ports.SCMObservation) {
				switch kind {
				case "CI pending":
					o.CI.Summary = string(domain.CIPending)
				case "draft":
					o.PR.Draft = true
				case "conflict":
					o.Mergeability.State = "conflicting"
				}
			}
			if kind == "changes requested" {
				scm.review.Decision = string(domain.ReviewChangesRequest)
			}
			if kind == "partial reviews" {
				scm.review.Partial = true
			}
			if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil || scm.merges != 0 {
				t.Fatal("fresh blocker ignored", scm.merges, err)
			}
		})
	}
}

func TestAutoMergeAllowsOnlyProviderConfirmedSettledAbsenceOfChecks(t *testing.T) {
	for _, kind := range []string{"settled none", "recent push", "a suite started", "a status exists", "unknown age", "provider unreadable"} {
		t.Run(kind, func(t *testing.T) {
			r, st, _, scm := autoMergeFixture(t)
			scm.adjust = func(o *ports.SCMObservation) { o.CI.Summary = string(domain.CIUnknown) }
			scm.headFacts.Since = time.Now().Add(-time.Hour)
			switch kind {
			case "recent push":
				scm.headFacts.Since = time.Now().Add(-10 * time.Second)
			case "a suite started":
				scm.headFacts.Started = 1
			case "a status exists":
				scm.headFacts.Statuses = 1
			case "unknown age":
				scm.headFacts.Since = time.Time{}
			case "provider unreadable":
				scm.headErr = errors.New("rate limited")
			}
			if err := r.exerciseQueueGuard(t.Context(), st.item, 7); err != nil {
				t.Fatal(err)
			}
			want := 0
			if kind == "settled none" {
				want = 1
			}
			if scm.merges != want {
				t.Fatalf("remote merges=%d want=%d", scm.merges, want)
			}
		})
	}
}

type unstackedPR struct{ ports.SCMStacker }

func (unstackedPR) PullRequestStack(context.Context, ports.SCMPRRef) (ports.SCMStack, bool, error) {
	return ports.SCMStack{}, false, nil
}

func TestImplementationMergeOneProviderBase(t *testing.T) {
	base := strings.Repeat("b", 40)
	for _, tc := range []struct {
		name, approved, fresh string
		merge                 bool
	}{
		{"same", base, base, true}, {"retarget", base, strings.Repeat("c", 40), false}, {"missing", base, "", false}, {"native", "", strings.Repeat("c", 40), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, st, sessions, scm := autoMergeFixture(t)
			sessions.task.StatusReadiness = "ready"
			st.reviews[0].WorkflowBaseSHA = tc.approved
			st.runtimeStore = &directMergeStore{}
			url := st.reviews[0].PRURL
			pr := st.prs[url]
			pr.BaseSHA = base
			st.prs[url] = pr
			scm.adjust = func(o *ports.SCMObservation) { o.PR.BaseSHA = tc.fresh }
			r.FeedbackReady = func(context.Context, domain.SessionID, string) (bool, error) { return true, nil }
			r.Merger = prsvc.NewActionService(prsvc.ActionDeps{Store: st, Reader: scm, Merger: scm, Stacker: unstackedPR{}})
			d, err := r.Delivery(t.Context(), st.item)
			if err != nil || !d.Readiness.OK() {
				t.Fatal(d, err)
			}
			check := d.Targets[0].Eligibility
			check.PRURL, check.HeadSHA = url, pr.HeadSHA
			svc := TaskMergeService{Runtime: r}
			err = svc.MergeOne(t.Context(), st.item, 7, check, func(context.Context) error { return nil })
			if scm.reads != 1 || (err == nil) != tc.merge || (scm.merges == 1) != tc.merge || !tc.merge && !errors.Is(err, ErrMergeNotSubmitted) {
				t.Fatalf("reads %d, merges %d, error %v", scm.reads, scm.merges, err)
			}
		})
	}
}

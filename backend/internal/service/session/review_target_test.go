package session

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/testenv"
)

type targetStore struct {
	*fakeStore
	ports.ReviewTargetStore
	saved   domain.ReviewTarget
	calls   int
	request domain.ReviewRequest
}

func (s *targetStore) SaveReviewRequest(_ context.Context, target domain.ReviewTarget, key string, publish bool) (domain.ReviewRequest, error) {
	s.saved = target
	s.calls++
	s.request = domain.ReviewRequest{ID: "request", TaskID: target.TaskID, RequestID: key, PR: target.PR, TargetSHA: target.PR.HeadSHA, Publish: publish, Status: "pending"}
	return s.request, nil
}
func TestReviewTargetResolvesProviderWithoutClaim(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	for _, tc := range []struct {
		name    string
		head    string
		url     string
		fetched bool
		wantErr bool
	}{
		{"owned PR", "sha1", "https://github.com/o/r/pull/7", true, false},
		{"provider unavailable", "", "", false, true},
		{"missing head", "", "https://github.com/o/r/pull/7", true, true},
		{"redirect across project", "sha1", "https://github.com/other/repo/pull/7", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &targetStore{fakeStore: newFakeStore()}
			st.sessions["review"] = domain.SessionRecord{ID: "review", ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview}
			st.projects["p"] = domain.ProjectRecord{ID: "p", RepoOriginURL: "https://github.com/o/r"}
			scm := fakeSCM{obs: ports.SCMObservation{Fetched: tc.fetched, PR: ports.SCMPRObservation{URL: tc.url, Number: 7, HeadSHA: tc.head}}}
			// No claimer is installed: this workflow must work without ownership services.
			svc := NewWithDeps(Deps{Store: st, SCM: scm})
			result, err := svc.ClaimPR(t.Context(), "review", "7", ClaimPROptions{Review: true, AllowTakeover: true})
			if (err != nil) != tc.wantErr {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if tc.wantErr {
				if st.calls != 0 {
					t.Fatal("failed lookup persisted a target")
				}
				return
			}
			if st.calls != 1 || result.ReviewRequest == nil || result.ReviewRequest.TargetSHA != "sha1" || len(result.TakenOverFrom) != 0 || st.saved.PR.SessionID != "" || st.saved.PR.Provider != "github" || st.saved.PR.Repo != "o/r" {
				t.Fatalf("bad target: %+v %+v", result, st.saved)
			}
			if _, err := svc.ClaimPR(t.Context(), "review", "7", ClaimPROptions{}); !errors.Is(err, domain.ErrTaskTypeIneligible) {
				t.Fatalf("review took implementation ownership: %v", err)
			}
		})
	}
}

func TestReviewTargetRejectsUnsupportedPublicationBeforeSaving(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	st := &targetStore{fakeStore: newFakeStore()}
	st.sessions["review"] = domain.SessionRecord{ID: "review", ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview}
	st.projects["p"] = domain.ProjectRecord{ID: "p", RepoOriginURL: "https://gitlab.com/o/r"}
	svc := NewWithDeps(Deps{Store: st, SCM: fakeSCM{obs: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "https://gitlab.com/o/r/-/merge_requests/7", Number: 7, HeadSHA: "sha1"}}}})
	if _, err := svc.RequestPRReview(t.Context(), "review", "7", "published", true); !errors.Is(err, ErrSCMUnavailable) || st.calls != 0 {
		t.Fatalf("unsupported publication saved: %v calls=%d", err, st.calls)
	}
	if _, err := svc.RequestPRReview(t.Context(), "review", "7", "internal", false); err != nil || st.calls != 1 {
		t.Fatalf("internal target rejected: %v calls=%d", err, st.calls)
	}
}

func (s *targetStore) GetReviewRequestByKey(_ context.Context, task domain.SessionID, key string) (domain.ReviewRequest, bool, error) {
	return s.request, s.request.TaskID == task && s.request.RequestID == key, nil
}

type targetCountingSCM struct {
	fakeSCM
	calls int
}

func (s *targetCountingSCM) FetchPullRequests(ctx context.Context, refs []ports.SCMPRRef) ([]ports.SCMObservation, error) {
	s.calls++
	return s.fakeSCM.FetchPullRequests(ctx, refs)
}

func TestReviewTargetRetryRecoversReceiptBeforeProvider(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	for _, state := range []string{"unavailable", "closed", "merged"} {
		t.Run(state, func(t *testing.T) {
			st := &targetStore{fakeStore: newFakeStore()}
			st.sessions["review"] = domain.SessionRecord{ID: "review", ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview}
			st.projects["p"] = domain.ProjectRecord{ID: "p", RepoOriginURL: "https://github.com/o/r"}
			provider := &targetCountingSCM{fakeSCM: fakeSCM{obs: ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "sha1"}}}}
			svc := NewWithDeps(Deps{Store: st, SCM: provider})
			first, err := svc.ClaimPR(t.Context(), "review", "7", ClaimPROptions{Review: true})
			if err != nil {
				t.Fatal(err)
			}
			provider.obs.PR.HeadSHA = "sha2"
			switch state {
			case "unavailable":
				provider.fetchErr = errors.New("provider unavailable")
			case "closed":
				provider.obs.PR.Closed = true
			case "merged":
				provider.obs.PR.Merged = true
			}
			// Recreate the service as after restart. A lost response must not require a
			// new provider observation or change the original attempt's SHA.
			svc = NewWithDeps(Deps{Store: st, SCM: provider})
			retry, err := svc.ClaimPR(t.Context(), "review", "7", ClaimPROptions{Review: true})
			if err != nil || retry.ReviewRequest == nil || retry.ReviewRequest.ID != first.ReviewRequest.ID || retry.ReviewRequest.TargetSHA != "sha1" {
				t.Fatalf("retry=%+v err=%v", retry, err)
			}
			for _, ref := range []string{"", "#7", "https://github.com/o/r/pull/7"} {
				receipt, err := svc.RequestPRReview(t.Context(), "review", ref, "initial", true)
				if err != nil || receipt.ID != first.ReviewRequest.ID {
					t.Fatalf("retry %q: %+v %v", ref, receipt, err)
				}
			}
			for _, conflict := range []struct {
				ref     string
				publish bool
			}{{"8", true}, {"https://github.com/other/r/pull/7", true}, {"7", false}} {
				if _, err := svc.RequestPRReview(t.Context(), "review", conflict.ref, "initial", conflict.publish); !errors.Is(err, domain.ErrTaskRequestConflict) {
					t.Fatalf("conflict: %v", err)
				}
			}
			if provider.calls != 1 || st.calls != 1 {
				t.Fatalf("retry used provider/persisted again: %d/%d", provider.calls, st.calls)
			}
			if _, err := svc.RequestPRReview(t.Context(), "review", "7", "later", true); err == nil {
				t.Fatal("new request bypassed fresh provider check")
			}
		})
	}
}

func TestReviewCreationValidatesTargetBeforeSpawn(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, true)
	for _, valid := range []bool{false, true} {
		t.Run(map[bool]string{false: "unavailable", true: "verified"}[valid], func(t *testing.T) {
			st := newFakeStore()
			st.projects["p"] = domain.ProjectRecord{ID: "p", RepoOriginURL: "https://github.com/o/r"}
			cmd := &fakeCommander{}
			svc := NewWithDeps(Deps{Store: st, Manager: cmd, SCM: fakeSCM{obs: ports.SCMObservation{Fetched: valid, PR: ports.SCMPRObservation{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "head"}}}})
			_, err := svc.DelegateTask(t.Context(), DelegateTaskInput{TaskType: domain.TaskPRReview, ProjectID: "p", Brief: "Check races", Review: &domain.ReviewLaunch{PR: "7", Publish: true}})
			if (err == nil) != valid || cmd.spawned != valid {
				t.Fatalf("spawned=%v err=%v", cmd.spawned, err)
			}
			if valid && (cmd.spawnedCfg.InitialReviewPR == nil || cmd.spawnedCfg.InitialReviewPR.HeadSHA != "head" || cmd.spawnedCfg.Review.Brief != "Check races") {
				t.Fatal("lost target or brief", cmd.spawnedCfg)
			}
		})
	}
}

func TestDisabledPRReviewRejectsSpawnAndRequest(t *testing.T) {
	testenv.SetPRReviewWorkflow(t, false)
	st := newFakeStore()
	st.projects["p"] = domain.ProjectRecord{ID: "p"}
	st.sessions["review"] = domain.SessionRecord{ID: "review", ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPRReview}
	cmd := &fakeCommander{}
	svc := NewWithDeps(Deps{Store: st, Manager: cmd})
	_, _, _, err := svc.Spawn(t.Context(), ports.SpawnConfig{Kind: domain.KindWorker, ProjectID: "p", TaskType: domain.TaskPRReview})
	if err == nil || !strings.Contains(err.Error(), "PR Review is temporarily disabled") || cmd.spawned {
		t.Fatalf("spawned=%t err=%v", cmd.spawned, err)
	}
	_, err = svc.RequestPRReview(t.Context(), "review", "7", "new", true)
	if !errors.Is(err, domain.ErrTaskTypeIneligible) || !strings.Contains(err.Error(), "PR Review is temporarily disabled") {
		t.Fatalf("request: %v", err)
	}
}

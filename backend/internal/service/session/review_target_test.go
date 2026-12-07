package session

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type targetStore struct {
	*fakeStore
	ports.ReviewTargetStore
	saved domain.ReviewTarget
	calls int
}

func (s *targetStore) SaveReviewRequest(_ context.Context, target domain.ReviewTarget, key string, publish bool) (domain.ReviewRequest, error) {
	s.saved = target
	s.calls++
	return domain.ReviewRequest{ID: "request", TaskID: target.TaskID, RequestID: key, PR: target.PR, TargetSHA: target.PR.HeadSHA, Publish: publish, Status: "pending"}, nil
}
func TestReviewTargetResolvesProviderWithoutClaim(t *testing.T) {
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

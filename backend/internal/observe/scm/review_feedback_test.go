package scm

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type completeReviewProvider struct {
	*fakeProvider
	completeCalls int
	result        *ports.SCMReviewObservation
}

func (p *completeReviewProvider) FetchCompleteReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	p.completeCalls++
	if p.result != nil {
		return *p.result, nil
	}
	return ports.SCMReviewObservation{Decision: string(domain.ReviewChangesRequest), Threads: []ports.SCMReviewThreadObservation{{ID: "older", Comments: []ports.SCMReviewCommentObservation{{ID: "finding", Body: "required"}}}}}, nil
}

func TestPollUsesCompleteFeedbackSnapshot(t *testing.T) {
	store := testStoreWithSession()
	local := knownPR(1)
	local.ReviewHash, local.Review, local.ReviewPartial = "old", domain.ReviewChangesRequest, true
	store.prs["p-1"] = []domain.PullRequest{local}
	provider := &completeReviewProvider{fakeProvider: &fakeProvider{
		repoGuards: map[string]ports.SCMGuardResult{prKey(testRepo, 0): {ETag: "repo", NotModified: true}},
		reviews:    map[string]ports.SCMReviewObservation{prKey(testRepo, 1): {Partial: true}},
	}}
	obs := newTestObserver(store, provider.fakeProvider, nil, time.Unix(210, 0).UTC())
	obs.provider = provider
	obs.Cache.RepoPRListETag[prKey(testRepo, 0)] = "repo"
	if err := obs.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if provider.completeCalls != 1 || provider.reviewCalls != 0 || len(store.writes) != 1 {
		t.Fatalf("did not choose complete fetch: complete=%d bounded=%d writes=%v", provider.completeCalls, provider.reviewCalls, store.writes)
	}
	written := store.writes[0]
	if written.pr.ReviewPartial || written.reviewMode != ports.ReviewWriteReplace || len(written.comments) != 1 || written.comments[0].Body != "required" {
		t.Fatalf("incomplete durable snapshot: %+v", written)
	}
}

// GitHub reviews submitted by the PR author can contain findings while the
// aggregate decision stays none. Publication verification must still cause a
// later complete fetch, without a push, manual refresh or another worker turn.
func TestPollPendingFeedbackRefreshesWithoutChangesRequested(t *testing.T) {
	for _, recovery := range []string{"normal", "failed fetch", "partial fetch", "restart"} {
		t.Run(recovery, func(t *testing.T) {
			store := testStoreWithSession()
			local := knownPR(1)
			local.ReviewHash = "before-findings"
			store.prs["p-1"] = []domain.PullRequest{local}
			observation := testObs(1)
			observation.PR.UpdatedAtProvider = time.Unix(90, 0).UTC()
			provider := &fakeProvider{
				observations: map[string]ports.SCMObservation{prKey(testRepo, 1): observation},
				reviews: map[string]ports.SCMReviewObservation{prKey(testRepo, 1): {
					Decision: string(domain.ReviewNone),
					Threads:  []ports.SCMReviewThreadObservation{{ID: "thread", Comments: []ports.SCMReviewCommentObservation{{ID: "finding", Body: "fix this"}}}},
				}},
			}
			lc := &fakeLifecycle{err: fmt.Errorf("publication verified: %w", domain.ErrReviewFeedbackSnapshotPending)}
			now := time.Unix(100, 0).UTC()
			obs := newTestObserver(store, provider, lc, now)
			poll := func() {
				t.Helper()
				if err := obs.Poll(t.Context()); err != nil {
					t.Fatal(err)
				}
				if len(store.writes) > 0 {
					store.prs["p-1"] = []domain.PullRequest{store.writes[len(store.writes)-1].pr}
				}
			}
			poll()
			if provider.reviewCalls != 1 {
				t.Fatalf("initial review calls = %d", provider.reviewCalls)
			}
			first := store.prs["p-1"][0].ReviewObservedAt
			// The provider timestamp and decision stay unchanged. Only the lifecycle
			// request can schedule another fetch after publication verification.
			now = now.Add(30 * time.Second)
			obs.clock = func() time.Time { return now }
			wantCalls := 2
			switch recovery {
			case "failed fetch":
				provider.reviewErr = fmt.Errorf("provider unavailable")
				poll()
				if !store.prs["p-1"][0].ReviewObservedAt.Equal(first) {
					t.Fatal("failed fetch advanced snapshot freshness")
				}
				provider.reviewErr = nil
				wantCalls++
			case "partial fetch":
				review := provider.reviews[prKey(testRepo, 1)]
				review.Partial = true
				provider.reviews[prKey(testRepo, 1)] = review
				poll()
				if !store.prs["p-1"][0].ReviewPartial {
					t.Fatal("partial snapshot lost its gate")
				}
				review.Partial = false
				provider.reviews[prKey(testRepo, 1)] = review
				wantCalls++
			case "restart":
				obs = newTestObserver(store, provider, lc, now)
				poll() // The unacknowledged durable hashes re-run lifecycle and rearm refresh.
				if provider.reviewCalls != 1 {
					t.Fatal("restart unexpectedly fetched before lifecycle rearmed refresh")
				}
			}
			if len(lc.observed) != 0 {
				t.Fatal("pending snapshot acknowledged")
			}
			now = now.Add(30 * time.Second)
			obs.clock = func() time.Time { return now }
			lc.err = nil
			poll()
			if provider.reviewCalls != wantCalls {
				t.Fatalf("pending publication did not refresh: review calls = %d, want %d", provider.reviewCalls, wantCalls)
			}
			if !store.prs["p-1"][0].ReviewObservedAt.After(first) {
				t.Fatal("fresh snapshot was not persisted")
			}
			if len(lc.observed) != 1 || len(lc.observed[0].Review.Threads) != 1 {
				t.Fatalf("complete feedback not delivered: %+v", lc.observed)
			}
			poll()
			if provider.reviewCalls != wantCalls || len(lc.observed) != 1 {
				t.Fatal("acknowledged snapshot was fetched or delivered again")
			}
		})
	}
}

func TestPollRunningPanelRetriesCIWithoutRefreshingReviewHistory(t *testing.T) {
	store := testStoreWithSession()
	local := knownPR(1)
	store.prs["p-1"] = []domain.PullRequest{local}
	observation := testObs(1)
	observation.CI.Summary = string(domain.CIPending)
	provider := &completeReviewProvider{fakeProvider: &fakeProvider{
		observations: map[string]ports.SCMObservation{prKey(testRepo, 1): observation},
	}}
	lc := &fakeLifecycle{err: domain.ErrReviewFeedbackPanelPending}
	now := time.Unix(100, 0).UTC()
	obs := newTestObserver(store, provider.fakeProvider, lc, now)
	provider.result = &ports.SCMReviewObservation{Decision: string(domain.ReviewNone), Threads: []ports.SCMReviewThreadObservation{{ID: "finding"}}}
	obs.provider = provider
	obs.clock = func() time.Time { return now }
	poll := func() {
		t.Helper()
		if err := obs.Poll(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(store.writes) == 0 {
			t.Fatal("CI lifecycle retry was lost")
		}
		store.prs["p-1"] = []domain.PullRequest{store.writes[len(store.writes)-1].pr}
		now = now.Add(30 * time.Second)
	}
	for range 4 {
		before := len(store.writes)
		poll()
		if len(store.writes) <= before || store.prs["p-1"][0].CIHash != local.CIHash {
			t.Fatal("running panel must keep lifecycle unacknowledged for retry")
		}
		if provider.completeCalls != 0 {
			t.Fatalf("running panel fetched complete history %d times", provider.completeCalls)
		}
	}
	// Completion switches lifecycle to the freshness gate. The next poll must
	// request a complete fetch even though the provider metadata did not change.
	lc.err = domain.ErrReviewFeedbackSnapshotPending
	poll()
	if provider.completeCalls != 0 {
		t.Fatal("fetch preceded completion signal")
	}
	lc.err = nil
	poll()
	if provider.completeCalls != 1 || len(lc.observed) != 1 || len(lc.observed[0].Review.Threads) != 1 {
		t.Fatalf("completion did not release fresh snapshot: fetches=%d observations=%+v", provider.completeCalls, lc.observed)
	}
	poll()
	if provider.completeCalls != 1 || len(lc.observed) != 1 {
		t.Fatal("acknowledged feedback repeated")
	}
}

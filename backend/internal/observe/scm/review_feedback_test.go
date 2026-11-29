package scm

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type completeReviewProvider struct {
	*fakeProvider
	completeCalls int
}

func (p *completeReviewProvider) FetchCompleteReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	p.completeCalls++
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

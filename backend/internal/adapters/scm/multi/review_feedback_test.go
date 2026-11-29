package multi

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type completeReviewProvider struct{ fakeProvider }

func (p *completeReviewProvider) FetchCompleteReviewThreads(context.Context, ports.SCMPRRef) (ports.SCMReviewObservation, error) {
	return ports.SCMReviewObservation{Threads: []ports.SCMReviewThreadObservation{{ID: "complete"}}}, nil
}

func (p *completeReviewProvider) HasPublishedReview(_ context.Context, _ ports.SCMPRRef, id string) (bool, error) {
	return id == "6102896316", nil
}

func TestReviewFeedbackCapabilitiesRouteByProvider(t *testing.T) {
	m := New(NamedProvider{Key: "github", Provider: &completeReviewProvider{}}, NamedProvider{Key: "gitlab", Provider: &fakeProvider{}})
	ref := ports.SCMPRRef{Repo: ports.SCMRepo{Provider: "github"}}
	result, err := m.FetchCompleteReviewThreads(t.Context(), ref)
	if err != nil || len(result.Threads) != 1 || result.Threads[0].ID != "complete" {
		t.Fatalf("complete fetch not routed: %+v %v", result, err)
	}
	if found, err := m.HasPublishedReview(t.Context(), ref, "6102896316"); err != nil || !found {
		t.Fatalf("specific lookup not routed: %v %v", found, err)
	}
	ref.Repo.Provider = "gitlab"
	if _, err := m.FetchCompleteReviewThreads(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	if _, err := m.HasPublishedReview(t.Context(), ref, "6102896316"); !errors.Is(err, ports.ErrSCMUnsupported) {
		t.Fatalf("unsupported publication lookup not explicit: %v", err)
	}
}

package scm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type passiveReviewTargets struct {
	countingBranchStates
	refs       []ports.SCMPRRef
	reconciled int
	fetched    int
}

func (p *passiveReviewTargets) ReconcileReviewTargets(ctx context.Context, fetch func(context.Context, ports.SCMPRRef) (ports.SCMObservation, error)) error {
	p.reconciled++ // Local saved merge reconciliation also runs without a fetcher.
	if fetch == nil {
		return nil
	}
	var failures []error
	for _, ref := range p.refs {
		obs, err := fetch(ctx, ref)
		if err != nil {
			failures = append(failures, err)
		}
		if obs.Fetched && obs.Error == nil {
			p.fetched++
		}
	}
	return errors.Join(failures...)
}

func TestPassiveReviewTargetsRespectProviderCooldown(t *testing.T) {
	for _, perObservation := range []bool{false, true} {
		t.Run(map[bool]string{false: "batch error", true: "observation error"}[perObservation], func(t *testing.T) {
			now := time.Unix(1000, 0).UTC()
			provider := &fakeProvider{observations: map[string]ports.SCMObservation{prKey(testRepo, 1): testObs(1), prKey(testRepo, 2): testObs(2)}}
			limit := &testRateLimitError{retryAfter: 2 * time.Minute}
			if perObservation {
				provider.fetchObsErrors = map[string]error{prKey(testRepo, 1): limit}
			} else {
				provider.fetchErr = limit
			}
			targets := &passiveReviewTargets{refs: []ports.SCMPRRef{{Repo: testRepo, Number: 1}, {Repo: testRepo, Number: 2}}}
			// Targets are independent of implementation-owned sessions/repositories.
			observer := newTestObserver(&fakeStore{}, provider, &fakeLifecycle{}, now)
			observer.branchStates = targets
			observer.clock = func() time.Time { return now }
			poll := func() {
				t.Helper()
				if err := observer.Poll(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			poll()
			if len(provider.fetchBatches) != 1 || targets.fetched != 0 {
				t.Fatalf("rate limit did not stop remaining targets: calls=%d fetched=%d", len(provider.fetchBatches), targets.fetched)
			}
			provider.fetchErr, provider.fetchObsErrors = nil, nil
			now = now.Add(time.Minute)
			poll()
			if len(provider.fetchBatches) != 1 || targets.reconciled != 2 {
				t.Fatalf("cooldown: calls=%d reconciled=%d", len(provider.fetchBatches), targets.reconciled)
			}
			now = now.Add(time.Minute)
			poll()
			if len(provider.fetchBatches) != 3 || targets.fetched != 2 {
				t.Fatalf("expiry did not resume targets: calls=%d fetched=%d", len(provider.fetchBatches), targets.fetched)
			}
			observer.setRateLimitCooldown(now, "github", time.Minute)
			poll()
			if len(provider.fetchBatches) != 3 {
				t.Fatal("existing provider cooldown bypassed")
			}
		})
	}
}

func TestPassiveReviewTargetsReconcileLocallyWithoutCredentials(t *testing.T) {
	provider := &fakeProvider{credentialGate: true, credentialOK: false}
	targets := &passiveReviewTargets{refs: []ports.SCMPRRef{{Repo: testRepo, Number: 1}, {Repo: testRepo, Number: 2}}}
	observer := newTestObserver(&fakeStore{}, provider, &fakeLifecycle{}, time.Unix(1000, 0))
	observer.branchStates = targets
	if err := observer.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if targets.reconciled != 1 || len(provider.fetchBatches) != 0 || provider.credentialChecks != 1 {
		t.Fatalf("local reconciliation=%d fetches=%d credential probes=%d", targets.reconciled, len(provider.fetchBatches), provider.credentialChecks)
	}
}

func TestPassiveReviewTargetsNeedNoCredentialsForLocalReconciliation(t *testing.T) {
	provider := &fakeProvider{credentialGate: true, credentialOK: false}
	targets := &passiveReviewTargets{}
	observer := newTestObserver(&fakeStore{}, provider, &fakeLifecycle{}, time.Unix(1000, 0))
	observer.branchStates = targets
	if err := observer.Poll(t.Context()); err != nil {
		t.Fatal(err)
	}
	if targets.reconciled != 1 || provider.credentialChecks != 0 || len(provider.fetchBatches) != 0 {
		t.Fatal("local reconciliation consulted provider")
	}
}

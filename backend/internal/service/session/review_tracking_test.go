package session

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type trackingStore struct {
	*fakeStore
	target      domain.ReviewTarget
	writes      int
	unavailable int
}

func (s *trackingStore) ListOpenReviewTargets(context.Context) ([]domain.ReviewTarget, error) {
	return []domain.ReviewTarget{s.target}, nil
}
func (s *trackingStore) ObserveReviewTarget(_ context.Context, target domain.ReviewTarget) error {
	s.target = target
	s.writes++
	return nil
}

func (s *trackingStore) RecordReviewObservationUnavailable(_ context.Context, _ domain.SessionID, _ time.Time) error {
	s.unavailable++
	return nil
}

type trackingManager struct {
	commander
	archived []domain.SessionID
}

func (m *trackingManager) ArchiveReviewedTarget(_ context.Context, id domain.SessionID) error {
	m.archived = append(m.archived, id)
	return nil
}

func TestReviewTrackingOnlyPersistsConfirmedProviderFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		obs     ports.SCMObservation
		wantErr bool
		writes  int
	}{
		{"new commits and failing CI", ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "new"}, CI: ports.SCMCIObservation{Summary: "failing"}}, false, 1},
		{"closed is not merged", ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "https://github.com/o/r/pull/7", Number: 7, Closed: true}}, false, 1},
		{"merged", ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "https://github.com/o/r/pull/7", Number: 7, Merged: true}}, false, 1},
		{"unavailable", ports.SCMObservation{}, false, 0},
		{"error with merge flag", ports.SCMObservation{Fetched: true, Error: errors.New("unavailable"), PR: ports.SCMPRObservation{Merged: true}}, true, 0},
		{"wrong identity", ports.SCMObservation{Fetched: true, PR: ports.SCMPRObservation{URL: "https://github.com/other/r/pull/7", Number: 7, Merged: true}}, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &trackingStore{fakeStore: newFakeStore(), target: domain.NewReviewTarget("review", "p", domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "reviewed"}, time.Now())}
			manager := &trackingManager{}
			svc := NewWithDeps(Deps{Store: st, Manager: manager})
			err := svc.ReconcileReviewTargets(t.Context(), func(context.Context, ports.SCMPRRef) (ports.SCMObservation, error) { return tc.obs, nil })
			if (err != nil) != tc.wantErr || st.writes != tc.writes {
				t.Fatalf("writes=%d err=%v", st.writes, err)
			}
			if tc.writes == 0 && st.unavailable != 1 {
				t.Fatalf("missing unavailable observation: %+v", st)
			}
			if tc.writes > 0 && (st.target.PR.Merged != tc.obs.PR.Merged || st.target.PR.SessionID != "") {
				t.Fatalf("unexpected target: %+v", st.target)
			}
		})
	}
}
func TestReviewTrackingRetriesSavedMergeAfterRestart(t *testing.T) {
	st := &trackingStore{fakeStore: newFakeStore(), target: domain.NewReviewTarget("review", "p", domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, Merged: true}, time.Now())}
	manager := &trackingManager{}
	svc := NewWithDeps(Deps{Store: st, Manager: manager})
	if err := svc.ReconcileReviewTargets(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(manager.archived) != 1 || st.writes != 0 {
		t.Fatalf("saved merge not reconciled: %+v writes=%d", manager.archived, st.writes)
	}
}

func TestReviewTrackingDefersUnmergedTargetsWithoutFetcher(t *testing.T) {
	st := &trackingStore{fakeStore: newFakeStore(), target: domain.NewReviewTarget("review", "p", domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7}, time.Now())}
	manager := &trackingManager{}
	svc := NewWithDeps(Deps{Store: st, Manager: manager})
	if err := svc.ReconcileReviewTargets(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if len(manager.archived) != 0 || st.writes != 0 {
		t.Fatal("unobserved target changed")
	}
}

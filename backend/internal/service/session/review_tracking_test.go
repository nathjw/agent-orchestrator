package session

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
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

func TestReviewTrackingPersistsExpiredFetchWithSQLite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := sqlitetest.MustOpen(t)
		now := time.Now().UTC()
		rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, TaskType: domain.TaskPRReview, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		target := domain.NewReviewTarget(rec.ID, "", domain.PullRequest{URL: "https://github.com/o/r/pull/7", Number: 7, HeadSHA: "reviewed"}, now.Add(-time.Minute))
		req, err := st.SaveReviewRequest(t.Context(), target, "first", false)
		if err != nil {
			t.Fatal(err)
		}
		svc := NewWithDeps(Deps{Store: st})
		err = svc.ReconcileReviewTargets(t.Context(), func(ctx context.Context, _ ports.SCMPRRef) (ports.SCMObservation, error) {
			<-ctx.Done()
			return ports.SCMObservation{}, ctx.Err()
		})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("want fetch deadline, got %v", err)
		}
		if t.Context().Err() != nil {
			t.Fatal("parent context cancelled")
		}
		task, found, err := st.GetTaskWorkflow(t.Context(), rec.ID)
		if err != nil || !found {
			t.Fatalf("read workflow: %v %v", found, err)
		}
		if !task.ReviewTarget.ObservationUnavailable || task.ReviewTarget.LastAttemptAt == nil || !task.ReviewTarget.LastAttemptAt.Equal(now) {
			t.Fatalf("timeout was not persisted: %+v", task.ReviewTarget)
		}
		if task.ReviewTarget.HeadSHA != "reviewed" || task.ReviewTarget.PR.Merged || task.Lifecycle != domain.TaskOpen || len(task.ReviewRequests) != 1 || task.ReviewRequests[0].ID != req.ID {
			t.Fatalf("timeout changed saved assignment: %+v", task)
		}
	})
}

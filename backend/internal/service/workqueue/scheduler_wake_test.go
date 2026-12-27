package workqueue

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// Hold one project inside Reconcile while another can finish every sweep.
type schedulerWakeStore struct {
	Store
	release           chan struct{}
	scans, slow, fast atomic.Int32
}

func (s *schedulerWakeStore) ListScheduledWorkQueues(_ context.Context, projects ...domain.ProjectID) ([]domain.ProjectWorkQueue, error) {
	s.scans.Add(1)
	if len(projects) > 0 {
		var queues []domain.ProjectWorkQueue
		for _, project := range projects {
			queues = append(queues, domain.ProjectWorkQueue{ProjectID: project})
		}
		return queues, nil
	}
	return []domain.ProjectWorkQueue{{ProjectID: "slow"}, {ProjectID: "fast"}}, nil
}

func (s *schedulerWakeStore) GetWorkQueue(ctx context.Context, project domain.ProjectID) (domain.ProjectWorkQueue, bool, error) {
	if project == "slow" {
		s.slow.Add(1)
		select {
		case <-s.release:
		case <-ctx.Done():
		}
	} else {
		s.fast.Add(1)
	}
	return domain.ProjectWorkQueue{}, false, nil
}

func (s *schedulerWakeStore) GetWorkQueueStateNotice(context.Context, domain.ProjectID) (domain.WorkQueueStateNotice, bool, error) {
	return domain.WorkQueueStateNotice{}, false, nil
}

func TestBusyQueueCoalescesWakeupsWithoutRescanningOtherProjects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &schedulerWakeStore{release: make(chan struct{})}
		s := New(Deps{Store: st})
		ctx, cancel := context.WithCancel(t.Context())
		done := s.Start(ctx)
		defer func() { cancel(); <-done }()

		check := func(scans, slow, fast int32) {
			t.Helper()
			synctest.Wait()
			gotScans, gotSlow, gotFast := st.scans.Load(), st.slow.Load(), st.fast.Load()
			if gotScans != scans || gotSlow != slow || gotFast != fast {
				t.Fatalf("scans=%d slow=%d fast=%d, want %d, %d, %d", gotScans, gotSlow, gotFast, scans, slow, fast)
			}
		}
		check(1, 1, 1)
		s.Wake()
		check(2, 1, 2)
		s.Wake()
		check(3, 1, 3)
		close(st.release)
		check(3, 2, 3)

		// The safety sweep must still pick up both projects after they go idle.
		time.Sleep(30 * time.Second)
		check(4, 3, 4)
	})
}

func TestBusyQueueDropsPendingPassOnShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &schedulerWakeStore{release: make(chan struct{})}
		s := New(Deps{Store: st})
		ctx, cancel := context.WithCancel(t.Context())
		done := s.Start(ctx)
		synctest.Wait()
		s.Wake()
		synctest.Wait()
		cancel()
		<-done
		if got := st.slow.Load(); got != 1 {
			t.Fatalf("slow project ran %d times, want one pass before shutdown", got)
		}
	})
}

func TestProjectWakesStayLocalAndCoalesce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := &schedulerWakeStore{release: make(chan struct{})}
		s := New(Deps{Store: st})
		ctx, cancel := context.WithCancel(t.Context())
		done := s.Start(ctx)
		defer func() { cancel(); <-done }()
		synctest.Wait()
		s.WakeProject("fast")
		synctest.Wait()
		close(st.release)
		synctest.Wait()
		if st.fast.Load() != 2 || st.slow.Load() != 1 {
			t.Fatal("a project wake rescheduled a different project")
		}
	})
	s := New(Deps{})
	for _, id := range []domain.ProjectID{"a", "b", "a"} {
		s.WakeProject(id)
	}
	<-s.wake
	if got := s.takeWakeProjects(); len(got) != 2 || !slices.Contains(got, "a") || !slices.Contains(got, "b") {
		t.Fatal(got)
	}
	s.WakeProject("a")
	s.Wake()
	s.WakeProject("b")
	<-s.wake
	if got := s.takeWakeProjects(); len(got) != 0 || len(s.wake) != 0 {
		t.Fatal("global wake did not supersede project wakes", got)
	}
}

func TestScheduledProjectFilterPreservesEligibility(t *testing.T) {
	s, st, _ := fixture(t)
	start(t, s)
	for _, id := range []string{"other", "stopped"} {
		if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: id, Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.View(t.Context(), domain.ProjectID(id)); err != nil {
			t.Fatal(err)
		}
	}
	q, _, err := st.GetWorkQueue(t.Context(), "other")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRunning(t.Context(), "other", q.Revision, true); err != nil {
		t.Fatal(err)
	}
	rows, err := st.ListScheduledWorkQueues(t.Context(), "p", "stopped", "missing")
	if err != nil || len(rows) != 1 || rows[0].ProjectID != "p" {
		t.Fatalf("targeted sweep: %v %v", rows, err)
	}
	rows, err = st.ListScheduledWorkQueues(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatalf("global sweep: %v %v", rows, err)
	}
}

// Archive between the service's active-project check and the SQLite transaction.
type archiveBeforeLaneUpdate struct{ *sqlite.Store }

func (st archiveBeforeLaneUpdate) UpdateWorkQueueLane(ctx context.Context, lane domain.WorkQueueLane, next domain.WorkQueueLaneSettings) error {
	if _, err := st.ArchiveProject(ctx, string(lane.ProjectID), time.Now()); err != nil {
		return err
	}
	return st.Store.UpdateWorkQueueLane(ctx, lane, next)
}

func TestGuardedLaneWake(t *testing.T) {
	t.Run("archive after project check", func(t *testing.T) {
		s, st, _ := fixture(t)
		lane := view(t, s).Lanes[0]
		s.d.Store = archiveBeforeLaneUpdate{st}
		err := s.UpdateLane(t.Context(), lane, domain.WorkQueueLaneSettings{Name: "Survey", MaxConcurrency: 1})
		var problem *apierr.Error
		if !errors.As(err, &problem) || problem.Code != "PROJECT_ARCHIVED" {
			t.Errorf("expected project archive conflict, got %v", err)
		}
		lanes, err := st.ListWorkQueueLanes(t.Context(), lane.ProjectID)
		if err != nil || !slices.Equal(lanes, []domain.WorkQueueLane{lane}) || len(s.wake) != 0 {
			t.Fatalf("archived lane %v, wake count %d, read error %v", lanes, len(s.wake), err)
		}
	})

	s, _, _ := fixture(t)
	lane := view(t, s).Lanes[0]
	stale := lane
	stale.Paused = true
	next := domain.WorkQueueLaneSettings{Name: "Survey", MaxConcurrency: 1}
	if err := s.UpdateLane(t.Context(), stale, next); err == nil || len(s.wake) != 0 {
		t.Fatal("stale edit woke scheduler or succeeded", err)
	}
	if err := s.UpdateLane(t.Context(), lane, next); err != nil {
		t.Fatal(err)
	}
	if len(s.wake) != 1 {
		t.Fatal("missing scheduler notification")
	}
	<-s.wake
	if projects := s.takeWakeProjects(); !slices.Equal(projects, []domain.ProjectID{"p"}) {
		t.Fatal(projects)
	}
	if err := s.UpdateLane(t.Context(), lane, next); err == nil || len(s.wake) != 0 {
		t.Fatal("replay woke scheduler or succeeded", err)
	}
}

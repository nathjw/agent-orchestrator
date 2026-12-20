package workqueue

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Hold one project inside Reconcile while another can finish every sweep.
type schedulerWakeStore struct {
	Store
	release           chan struct{}
	scans, slow, fast atomic.Int32
}

func (s *schedulerWakeStore) ListScheduledWorkQueues(context.Context) ([]domain.ProjectWorkQueue, error) {
	s.scans.Add(1)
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

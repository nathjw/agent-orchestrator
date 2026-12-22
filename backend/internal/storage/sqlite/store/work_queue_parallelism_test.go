package store_test

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func queueFlaggedItem(t *testing.T, s *sqlite.Store, p domain.ProjectID, id, lane string, parallelisable bool) domain.WorkQueueItem {
	t.Helper()
	i, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: id, CreationHash: "hash-" + id, ProjectID: p, LaneID: lane, Prompt: "Parallel work", Parallelisable: parallelisable, Settings: queueSettings(), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func claimRunningItem(t *testing.T, s *sqlite.Store, p domain.ProjectID, attempt string) (domain.WorkQueueItem, bool) {
	t.Helper()
	i, ok, err := s.ClaimWorkQueueItem(t.Context(), p, attempt, "dispatch-"+attempt, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		i.Phase = "running"
		i.LeadSessionID = domain.SessionID("lead-" + i.ID)
		updateQueueItem(t, s, i)
	}
	return i, ok
}

func TestWorkQueueLaneConcurrencyDefaultsAndValidation(t *testing.T) {
	s, p := queueFixture(t)
	lanes, err := s.ListWorkQueueLanes(t.Context(), p)
	if err != nil || len(lanes) != 1 || lanes[0].MaxConcurrency != domain.DefaultWorkQueueLaneConcurrency {
		t.Fatalf("default lane concurrency = %+v %v", lanes, err)
	}
	created, err := s.CreateWorkQueueLane(t.Context(), domain.WorkQueueLane{ID: "lane-b", ProjectID: p, Name: "Other", CreatedAt: time.Now()})
	if err != nil || created.MaxConcurrency != domain.DefaultWorkQueueLaneConcurrency {
		t.Fatalf("created lane default concurrency = %+v %v", created, err)
	}
	if err := s.SetWorkQueueLaneConcurrency(t.Context(), p, "lane-a", 5); err != nil {
		t.Fatal(err)
	}
	lanes, err = s.ListWorkQueueLanes(t.Context(), p)
	if err != nil || lanes[0].MaxConcurrency != 5 {
		t.Fatalf("updated lane concurrency = %+v %v", lanes, err)
	}
	for _, invalid := range []int{0, -1, domain.MaxWorkQueueLaneConcurrency + 1} {
		if err := s.SetWorkQueueLaneConcurrency(t.Context(), p, "lane-a", invalid); err == nil {
			t.Fatalf("accepted invalid concurrency %d", invalid)
		}
	}
	for _, invalid := range []int{-1, domain.MaxWorkQueueLaneConcurrency + 1} {
		if _, err := s.CreateWorkQueueLane(t.Context(), domain.WorkQueueLane{ID: "bad", ProjectID: p, Name: "Bad", MaxConcurrency: invalid, CreatedAt: time.Now()}); err == nil {
			t.Fatalf("created lane with invalid concurrency %d", invalid)
		}
	}
}

func TestWorkQueueParallelCompatibilityAndLaneCapacity(t *testing.T) {
	for _, tc := range []struct {
		name      string
		firstFlag bool
		nextFlag  bool
		concur    int
		wantNext  bool
	}{
		{"unflagged running and next", false, false, 2, false},
		{"unflagged running and parallelisable next", false, true, 2, true},
		{"parallelisable running and unflagged next", true, false, 2, true},
		{"parallelisable running and parallelisable next", true, true, 2, true},
		{"parallelisable items still respect lane limit", true, true, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := queueFixture(t)
			if tc.concur != domain.DefaultWorkQueueLaneConcurrency {
				if err := s.SetWorkQueueLaneConcurrency(t.Context(), p, "lane-a", tc.concur); err != nil {
					t.Fatal(err)
				}
			}
			first := queueFlaggedItem(t, s, p, "first", "lane-a", tc.firstFlag)
			next := queueFlaggedItem(t, s, p, "next", "lane-a", tc.nextFlag)
			enableQueue(t, s, p)
			claimed, ok := claimRunningItem(t, s, p, "first")
			if !ok || claimed.ID != first.ID {
				t.Fatalf("first claim = %+v %v", claimed, ok)
			}
			claimed, ok = claimRunningItem(t, s, p, "next")
			if ok != tc.wantNext || tc.wantNext && claimed.ID != next.ID {
				t.Fatalf("next claim = %+v %v, want %v", claimed, ok, tc.wantNext)
			}
		})
	}
}

func TestWorkQueueLaneCapacityCountsActiveItemsAndKeepsLanesIndependent(t *testing.T) {
	s, p := queueFixture(t)
	if _, err := s.CreateWorkQueueLane(t.Context(), domain.WorkQueueLane{ID: "lane-b", ProjectID: p, Name: "Other", MaxConcurrency: 1, CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	a1 := queueFlaggedItem(t, s, p, "a1", "lane-a", true)
	a2 := queueFlaggedItem(t, s, p, "a2", "lane-a", true)
	a3 := queueFlaggedItem(t, s, p, "a3", "lane-a", true)
	queueFlaggedItem(t, s, p, "a4", "lane-a", false)
	enableQueue(t, s, p)
	if got, ok := claimRunningItem(t, s, p, "a1"); !ok || got.ID != a1.ID {
		t.Fatalf("first claim = %+v %v", got, ok)
	}
	if got, ok := claimRunningItem(t, s, p, "a2"); !ok || got.ID != a2.ID {
		t.Fatalf("second parallel claim = %+v %v", got, ok)
	}
	if _, ok := claimRunningItem(t, s, p, "a3"); ok {
		t.Fatal("lane exceeded its default concurrency of two")
	}
	b1 := queueFlaggedItem(t, s, p, "b1", "lane-b", false)
	if got, ok := claimRunningItem(t, s, p, "b1"); !ok || got.ID != b1.ID {
		t.Fatalf("other lane was blocked by lane-a capacity: %+v %v", got, ok)
	}

	if err := s.SetWorkQueueLaneConcurrency(t.Context(), p, "lane-a", 3); err != nil {
		t.Fatal(err)
	}
	if got, ok := claimRunningItem(t, s, p, "a3"); !ok || got.ID != a3.ID {
		t.Fatalf("raised lane concurrency did not admit third item: %+v %v", got, ok)
	}
	if _, ok := claimRunningItem(t, s, p, "a4"); ok {
		t.Fatal("lane exceeded raised concurrency of three")
	}
}

func TestWorkQueueUnflaggedActiveBlocksAnotherUnflaggedItemDespiteCapacity(t *testing.T) {
	s, p := queueFixture(t)
	if err := s.SetWorkQueueLaneConcurrency(t.Context(), p, "lane-a", 3); err != nil {
		t.Fatal(err)
	}
	unflagged := queueFlaggedItem(t, s, p, "unflagged", "lane-a", false)
	parallel := queueFlaggedItem(t, s, p, "parallel", "lane-a", true)
	queueFlaggedItem(t, s, p, "blocked", "lane-a", false)
	enableQueue(t, s, p)
	if got, ok := claimRunningItem(t, s, p, "unflagged"); !ok || got.ID != unflagged.ID {
		t.Fatalf("first claim = %+v %v", got, ok)
	}
	if got, ok := claimRunningItem(t, s, p, "parallel"); !ok || got.ID != parallel.ID {
		t.Fatalf("flagged candidate did not run beside active work: %+v %v", got, ok)
	}
	if _, ok := claimRunningItem(t, s, p, "blocked"); ok {
		t.Fatal("unflagged item started while an unflagged item remained active")
	}
}

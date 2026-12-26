package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestCompletedWorkReleasesLaneAndProtectsHistory(t *testing.T) {
	for _, outcome := range []string{"completed", "cancelled"} {
		t.Run(outcome, func(t *testing.T) {
			s, p := queueFixture(t)
			if _, err := s.CreateWorkQueueLane(t.Context(), domain.WorkQueueLane{ID: "lane-b", ProjectID: p, Name: "Other", CreatedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			item := queueItem(t, s, p, "done", "lane-a")
			now := time.Now()
			item.State, item.Phase, item.Outcome, item.CompletedAt = "completed", "completed", outcome, &now
			updateQueueItem(t, s, item)
			item = readQueueItem(t, s, item.ID)
			if item.LaneID == "lane-a" {
				t.Fatal("completed work retained execution lane")
			}
			if err := s.DeleteWorkQueueLane(t.Context(), p, "lane-a"); err != nil {
				t.Fatal(err)
			}
			if got := readQueueItem(t, s, item.ID); got.Outcome != outcome || got.Prompt != item.Prompt || got.LaneID != item.LaneID {
				t.Fatal("lost history", got)
			}
			lanes, err := s.ListWorkQueueLanes(t.Context(), p)
			if err != nil || len(lanes) != 1 || lanes[0].ID != "lane-b" {
				t.Fatal("system lane exposed", lanes, err)
			}
			for _, mutate := range []func() error{
				func() error { return s.DeleteWorkQueueLane(t.Context(), p, item.LaneID) },
				func() error { return s.RenameWorkQueueLane(t.Context(), p, item.LaneID, "Changed") },
				func() error { return s.SetWorkQueueLanePaused(t.Context(), p, item.LaneID, true) },
				func() error { return s.DeleteWorkQueueLane(t.Context(), p, "lane-b") },
			} {
				if err := mutate(); !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatal("system/final lane mutation", err)
				}
			}
			for _, draft := range []bool{false, true} {
				bad := domain.WorkQueueItem{ID: "bad", CreationHash: "bad", ProjectID: p, LaneID: item.LaneID, Prompt: "No", Draft: draft, Settings: queueSettings(), CreatedAt: now}
				if _, err := s.CreateWorkQueueItem(t.Context(), bad); !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatal("created work in completed", err)
				}
				pending := queueItem(t, s, p, "pending", "lane-b")
				pending.LaneID, pending.Draft = item.LaneID, draft
				if err := s.EditWorkQueueItem(t.Context(), pending); !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatal("edited work into completed", err)
				}
				if err := s.MoveWorkQueueItem(t.Context(), p, pending.ID, item.LaneID, "", "", pending.Revision, now); !errors.Is(err, domain.ErrWorkQueueConflict) {
					t.Fatal("moved work into completed", err)
				}
			}
		})
	}
}

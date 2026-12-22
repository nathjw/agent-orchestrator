package workqueue

import (
	"fmt"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func addParallel(t *testing.T, s *Service, id, lane string, parallelisable bool) domain.WorkQueueItem {
	t.Helper()
	v, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: id, LaneID: lane, Prompt: "Implement " + id, Parallelisable: &parallelisable})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func sweepUntil(t *testing.T, s *Service, description string, check func() bool) {
	t.Helper()
	for range 40 {
		if check() {
			return
		}
		if _, err := s.Reconcile(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
	if !check() {
		t.Fatal(description)
	}
}

func TestLaneConcurrencyDefaultsValidationAndUpdates(t *testing.T) {
	s, _, _ := fixture(t)
	if got := view(t, s).Lanes[0]; got.MaxConcurrency != domain.DefaultWorkQueueLaneConcurrency {
		t.Fatalf("default lane concurrency = %+v", got)
	}
	created, err := s.AddLaneWithConcurrency(t.Context(), "p", "Wide", 4)
	if err != nil || created.MaxConcurrency != 4 {
		t.Fatalf("created lane = %+v %v", created, err)
	}
	if err := s.SetLaneConcurrency(t.Context(), "p", created.ID, 7); err != nil {
		t.Fatal(err)
	}
	lanes := view(t, s).Lanes
	if lanes[1].MaxConcurrency != 7 {
		t.Fatalf("lane concurrency did not persist: %+v", lanes[1])
	}
	for _, invalid := range []int{0, -1, domain.MaxWorkQueueLaneConcurrency + 1} {
		if err := s.SetLaneConcurrency(t.Context(), "p", created.ID, invalid); err == nil {
			t.Fatalf("accepted invalid lane concurrency %d", invalid)
		}
		if _, err := s.AddLaneWithConcurrency(t.Context(), "p", fmt.Sprintf("Bad %d", invalid), invalid); err == nil {
			t.Fatalf("created lane with invalid concurrency %d", invalid)
		}
	}
	if err := s.SetLaneConcurrency(t.Context(), "p", "missing", 2); err == nil {
		t.Fatal("updated a missing lane")
	}
	if err := s.SetLaneConcurrency(t.Context(), "other", created.ID, 2); err == nil {
		t.Fatal("updated a lane in another project scope")
	}
}

func TestParallelisableItemCreateEditAndSummary(t *testing.T) {
	s, _, _ := fixture(t)
	lane := view(t, s).Lanes[0].ID
	parallel := addParallel(t, s, "parallel", lane, true)
	if !parallel.Parallelisable {
		t.Fatal("create lost the parallelisable flag")
	}
	if got := view(t, s).Items[0]; !got.Parallelisable {
		t.Fatal("summary lost the parallelisable flag")
	}
	plain := add(t, s, "plain", lane)
	if plain.Parallelisable {
		t.Fatal("omitted parallelisable defaulted true")
	}
	flag := true
	edited, err := s.Edit(t.Context(), "p", plain.ID, ItemInput{Title: plain.Title, Prompt: plain.Prompt, LaneID: lane, Revision: plain.Revision, Parallelisable: &flag})
	if err != nil || !edited.Parallelisable {
		t.Fatalf("edit did not enable parallelisable: %+v %v", edited, err)
	}
	off := false
	edited, err = s.Edit(t.Context(), "p", plain.ID, ItemInput{Title: plain.Title, Prompt: plain.Prompt, LaneID: lane, Revision: edited.Revision, Parallelisable: &off})
	if err != nil || edited.Parallelisable {
		t.Fatalf("edit did not disable parallelisable: %+v %v", edited, err)
	}
	// Omitted on edit preserves the saved value.
	edited, err = s.Edit(t.Context(), "p", parallel.ID, ItemInput{Title: parallel.Title, Prompt: parallel.Prompt, LaneID: lane, Revision: parallel.Revision})
	if err != nil || !edited.Parallelisable {
		t.Fatalf("omitted flag cleared parallelisable: %+v %v", edited, err)
	}
	// Explicit false and omission are the same idempotent creation request.
	explicitFalse := false
	created, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "explicit-false", LaneID: lane, Prompt: "Implement explicit-false", Parallelisable: &explicitFalse})
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "explicit-false", LaneID: lane, Prompt: "Implement explicit-false"})
	if err != nil || replay.ID != created.ID || replay.Parallelisable {
		t.Fatalf("explicit false was not idempotent: %+v %v", replay, err)
	}
}

func TestSchedulerRunsParallelItemsUpToLaneConcurrency(t *testing.T) {
	s, _, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	a1 := add(t, s, "a1", lane)
	a2 := addParallel(t, s, "a2", lane, true)
	a3 := addParallel(t, s, "a3", lane, true)
	a4 := addParallel(t, s, "a4", lane, false)
	start(t, s)
	sweepUntil(t, s, "flagged second item did not run beside the first", func() bool {
		return read(t, s, a1.ID).Phase == "running" && read(t, s, a2.ID).Phase == "running"
	})
	if got := read(t, s, a3.ID); got.State != "pending" {
		t.Fatalf("lane exceeded its default concurrency: %+v", got)
	}
	rt.ready[a1.ID] = true
	sweepUntil(t, s, "completed item did not release capacity for the next parallel item", func() bool {
		return read(t, s, a1.ID).State == "completed" && read(t, s, a3.ID).Phase == "running"
	})
	if got := read(t, s, a4.ID); got.State != "pending" {
		t.Fatalf("lane exceeded concurrency after replacement start: %+v", got)
	}
	rt.ready[a2.ID] = true
	sweepUntil(t, s, "parallelisable running item did not admit the unflagged next item", func() bool {
		return read(t, s, a2.ID).State == "completed" && read(t, s, a4.ID).Phase == "running"
	})
}

func TestSchedulerParallelisableRunningItemAdmitsUnflaggedNext(t *testing.T) {
	s, _, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	first := addParallel(t, s, "first", lane, true)
	next := add(t, s, "next", lane)
	start(t, s)
	sweepUntil(t, s, "parallelisable running item did not admit an unflagged item", func() bool {
		return read(t, s, first.ID).Phase == "running" && read(t, s, next.ID).Phase == "running"
	})
	rt.ready[first.ID] = true
	sweepUntil(t, s, "completion did not settle", func() bool { return read(t, s, first.ID).State == "completed" })
}

func TestSchedulerLaneConcurrencyOneSerializesParallelItems(t *testing.T) {
	s, _, rt := fixture(t)
	lane := view(t, s).Lanes[0].ID
	if err := s.SetLaneConcurrency(t.Context(), "p", lane, 1); err != nil {
		t.Fatal(err)
	}
	first := addParallel(t, s, "first", lane, true)
	next := addParallel(t, s, "next", lane, true)
	start(t, s)
	sweepUntil(t, s, "lane concurrency one did not start the first item", func() bool {
		return read(t, s, first.ID).Phase == "running"
	})
	for range 6 {
		if _, err := s.Reconcile(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(t, s, next.ID); got.State != "pending" {
		t.Fatalf("max concurrency 1 allowed parallel overlap: %+v", got)
	}
	rt.ready[first.ID] = true
	sweepUntil(t, s, "lane concurrency one did not advance after completion", func() bool {
		return read(t, s, first.ID).State == "completed" && read(t, s, next.ID).Phase == "running"
	})
}

func TestSchedulerRaisedLaneConcurrencyAdmitsWaitingItem(t *testing.T) {
	s, _, _ := fixture(t)
	lane := view(t, s).Lanes[0].ID
	first := addParallel(t, s, "first", lane, true)
	second := addParallel(t, s, "second", lane, true)
	third := addParallel(t, s, "third", lane, true)
	start(t, s)
	sweepUntil(t, s, "default concurrency did not fill", func() bool {
		return read(t, s, first.ID).Phase == "running" && read(t, s, second.ID).Phase == "running"
	})
	if got := read(t, s, third.ID); got.State != "pending" {
		t.Fatalf("third parallel item ignored the default lane limit: %+v", got)
	}
	if err := s.SetLaneConcurrency(t.Context(), "p", lane, 3); err != nil {
		t.Fatal(err)
	}
	sweepUntil(t, s, "raised lane concurrency did not admit the waiting item", func() bool {
		return read(t, s, third.ID).Phase == "running"
	})
}

func TestSchedulerDrainsParallelLaneForWaitingFollowup(t *testing.T) {
	s, st, rt, waiting := followupFixture(t)
	lane := view(t, s).Lanes[0].ID
	rt.ready[waiting.ID], rt.merged[waiting.ID] = false, false
	first := addParallel(t, s, "first", lane, true)
	second := addParallel(t, s, "second", lane, true)
	replacement := addParallel(t, s, "replacement", lane, true)
	sweepUntil(t, s, "default concurrency did not fill the lane", func() bool {
		return read(t, s, first.ID).Phase == "running" && read(t, s, second.ID).Phase == "running"
	})
	if got := read(t, s, replacement.ID); got.State != "pending" {
		t.Fatalf("replacement ignored lane concurrency: %+v", got)
	}
	// A new PR makes the completed item an eligible follow-up waiting for this lane.
	followupPR(t, st, waiting, 2)
	sweep(t, s, 3)
	if got := read(t, s, waiting.ID); got.State != "completed" {
		t.Fatalf("follow-up reopened before the lane drained: %+v", got)
	}
	rt.ready[first.ID] = true
	sweep(t, s, 3)
	if got := read(t, s, first.ID); got.State != "completed" {
		t.Fatalf("first parallel item did not complete: %+v", got)
	}
	if got := read(t, s, replacement.ID); got.State != "pending" {
		t.Fatalf("replacement refilled the lane while the follow-up waited: %+v", got)
	}
	if got := read(t, s, waiting.ID); got.State != "completed" {
		t.Fatalf("follow-up reopened while the lane was still occupied: %+v", got)
	}
	rt.ready[second.ID] = true
	sweepUntil(t, s, "waiting follow-up did not reopen after the lane drained", func() bool {
		return read(t, s, second.ID).State == "completed" && read(t, s, waiting.ID).State == "in_progress"
	})
	sweepUntil(t, s, "replacement did not run alongside the reopened follow-up", func() bool {
		return read(t, s, replacement.ID).Phase == "running"
	})
}

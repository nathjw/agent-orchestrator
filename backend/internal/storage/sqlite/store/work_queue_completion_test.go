package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestWorkQueueCompletionAtomicallyConsumesOnlyDeliveryPauses(t *testing.T) {
	dir := t.TempDir()
	s := sqlitetest.MustOpenAt(t, dir)
	seedProject(t, s, "p")
	if err := s.EnsureWorkQueue(t.Context(), "p", "lane-a", time.Now()); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, "p", "complete-with-pause", "lane-a")
	enableQueue(t, s, "p")
	item, claimed, err := s.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", time.Now())
	if err != nil || !claimed {
		t.Fatal("delivery not admitted", claimed, err)
	}
	for _, generation := range []int64{1, 2} {
		if err := s.SaveWorkQueuePause(t.Context(), item.ID, generation, domain.WorkQueuePause{Generation: generation, Agents: []domain.SessionID{"retained-owner"}, Stopped: true}); err != nil {
			t.Fatal(err)
		}
	}
	item.Phase = "blocked"
	updateQueueItem(t, s, item)
	item = readQueueItem(t, s, item.ID)
	if _, found, err := s.GetWorkQueuePause(t.Context(), item.ID); err != nil || !found {
		t.Fatal("non-completion discarded resumable ownership", found, err)
	}
	now := time.Now()
	completion := item
	completion.State, completion.Phase, completion.Outcome, completion.CompletedAt = "completed", "completed", "completed", &now
	raw := openRawDB(t, dir)
	if _, err := raw.ExecContext(t.Context(), `CREATE TRIGGER reject_pause_retirement BEFORE DELETE ON work_queue_pauses BEGIN SELECT RAISE(ABORT,'retirement failed'); END;`); err != nil {
		t.Fatal(err)
	}
	seq, err := s.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateWorkQueueItem(t.Context(), completion); err == nil {
		t.Fatal("completion committed without consuming its delivery pauses")
	}
	if got := readQueueItem(t, s, item.ID); got.State != item.State || got.Revision != item.Revision || got.CompletedAt != nil {
		t.Fatal("failed pause retirement committed partial completion", got)
	}
	if after, err := s.LatestSeq(t.Context()); err != nil || after != seq {
		t.Fatal("rolled-back completion emitted CDC", seq, after, err)
	}
	if _, err := raw.ExecContext(t.Context(), `DROP TRIGGER reject_pause_retirement`); err != nil {
		t.Fatal(err)
	}
	stale := completion
	stale.Revision--
	if err := s.UpdateWorkQueueItem(t.Context(), stale); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("stale completion changed captured ownership", err)
	}
	if n := countRows(t, raw, `SELECT COUNT(*) FROM work_queue_pauses WHERE item_id=?`, item.ID); n != 2 {
		t.Fatal("failed completion consumed delivery ownership", n)
	}
	if err := s.UpdateWorkQueueItem(t.Context(), completion); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, raw, `SELECT COUNT(*) FROM work_queue_pauses WHERE item_id=?`, item.ID); n != 0 {
		t.Fatal("successful completion retained an older-generation pause", n)
	}
	// A later delivered follow-up owns its own capture. Late workflow writers
	// cannot consume it through the now-closed delivery's completion path.
	if err := s.SaveWorkQueuePause(t.Context(), item.ID, 3, domain.WorkQueuePause{Generation: 3, Agents: []domain.SessionID{"new-followup"}}); err != nil {
		t.Fatal(err)
	}
	seq, err = s.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.UpdateWorkQueueItem(t.Context(), completion); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("completed delivery accepted a late workflow write", err)
	}
	if pause, found, err := s.GetWorkQueuePause(t.Context(), item.ID); err != nil || !found || pause.Generation != 3 {
		t.Fatal("late completion consumed a genuine follow-up capture", pause, found, err)
	}
	if after, err := s.LatestSeq(t.Context()); err != nil || after != seq {
		t.Fatal("rejected completion wrote follow-up history", seq, after, err)
	}
}

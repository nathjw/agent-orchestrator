package store_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestTaskAutoMergePolicyPersistsAndFencesStaleObservations(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "merge")
	rec := sampleRecord("merge")
	lead, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.TaskAutoMerge(t.Context(), lead.ID)
	if err != nil || p.Enabled || p.Revision != 0 || p.State != "off" {
		t.Fatalf("default: %+v %v", p, err)
	}
	p, err = s.SetTaskAutoMerge(t.Context(), lead.ID, true, 0)
	if err != nil || !p.Enabled || p.Owner != "task" {
		t.Fatalf("enable: %+v %v", p, err)
	}
	saved, err := s.TaskAutoMerge(t.Context(), lead.ID)
	if err != nil || saved != p {
		t.Fatalf("reload: %+v %v", saved, err)
	}
	if _, err = s.SetTaskAutoMerge(t.Context(), lead.ID, false, 0); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	off, err := s.SetTaskAutoMerge(t.Context(), lead.ID, false, p.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ObserveTaskAutoMerge(t.Context(), p, "merged", "stale success"); err != nil {
		t.Fatal(err)
	}
	saved, err = s.TaskAutoMerge(t.Context(), lead.ID)
	if err != nil || saved != off {
		t.Fatalf("stale observation overwrote off: %+v %v", saved, err)
	}
	rows, err := s.ListTaskAutoMerge(t.Context())
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

func TestTaskAutoMergeRevocationSurvivesBriefContention(t *testing.T) {
	s := newTestStore(t)
	seedProject(t, s, "merge")
	rec := sampleRecord("merge")
	rec.AutoMergeEnabled = true
	lead, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := s.TaskAutoMerge(t.Context(), lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	holdTaskWriterBriefly(t, s, lead.ID)
	off, err := s.SetTaskAutoMerge(t.Context(), lead.ID, false, policy.Revision)
	if err != nil || off.Enabled {
		t.Fatal("revocation timed out", err)
	}
}

// Hold the writer longer than a background budget scan's per-task slice.
// No durable operation owns this task.
func holdTaskWriterBriefly(t *testing.T, s *sqlite.Store, id domain.SessionID) {
	t.Helper()
	_, release, err := s.AcquireTaskMutation(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(150*time.Millisecond, release)
	t.Cleanup(func() {
		if timer.Stop() {
			release()
		}
	})
}

func TestTaskAutoMergeCreationAndQueueOwnership(t *testing.T) {
	s, p := queueFixture(t)
	rec := sampleRecord(string(p))
	rec.AutoMergeEnabled = true
	lead, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := s.TaskAutoMerge(t.Context(), lead.ID)
	if err != nil || !policy.Enabled {
		t.Fatal(policy, err)
	}
	item := queueItem(t, s, p, "owned", "lane-a")
	queued, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, Harness: domain.HarnessOpenCodeV2, ClientRequestID: "work:queue-lead-" + item.ID, AutoMergeEnabled: true, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	policy, err = s.TaskAutoMerge(t.Context(), queued.ID)
	if err != nil || policy.Owner != "queue" || policy.Enabled {
		t.Fatalf("queue policy did not win: %+v %v", policy, err)
	}
	if _, err = s.SetTaskAutoMerge(t.Context(), queued.ID, true, policy.Revision); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatalf("queue edit accepted: %v", err)
	}
}

func TestTaskAutoMergeSurvivesDatabaseReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlitetest.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seedProject(t, s, "merge")
	rec := sampleRecord("merge")
	rec.AutoMergeEnabled = true
	lead, err := s.CreateSession(t.Context(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, err := s.TaskAutoMerge(t.Context(), lead.ID)
	if err != nil || !p.Enabled || p.Owner != "task" {
		t.Fatal(p, err)
	}
	rows, err := s.ListTaskAutoMerge(t.Context())
	if err != nil || len(rows) != 1 || rows[0].TaskID != lead.ID {
		t.Fatal(rows, err)
	}
}

func TestTaskAutoMergeWorkIgnoresSettledHistoryBeforeApplyingBound(t *testing.T) {
	s := newTestStore(t)
	lead := coordinationCallerFixture(t, s, "merge-history")
	peer := coordinationCallerFixture(t, s, "peer")
	childRec := sampleRecord("merge-history")
	childRec.TaskParentID = lead
	child, err := s.CreateSession(t.Context(), childRec)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 1001 {
		caller := lead
		if n%2 == 0 {
			caller = child.ID
		}
		w := coordinatedRequest(fmt.Sprintf("history-%d", n), caller, peer)
		if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishCoordinationWork(t.Context(), w.ID, "completed", "done", "", time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := s.SetCoordinationWakeState(t.Context(), w.ID, "accepted", "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.ListTaskAutoMergeWork(t.Context(), lead)
	if err != nil || len(rows) != 0 {
		t.Fatalf("settled history still counts: %d %v", len(rows), err)
	}
	for _, tc := range []struct{ id, phase, outcome, wake string }{
		{"pending", "pending", "", "pending"},
		{"dispatching", "dispatching", "", "pending"},
		{"running", "running", "", "pending"},
		{"callback-pending", "finished", "completed", "pending"},
		{"callback-dispatching", "finished", "completed", "dispatching"},
		{"unknown-outcome", "finished", "delivery_unknown", "accepted"},
		{"unknown-callback", "finished", "completed", "delivery_unknown"},
	} {
		w := coordinatedRequest(tc.id, peer, child.ID)
		if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
			t.Fatal(err)
		}
		if tc.phase == "dispatching" || tc.phase == "running" {
			if _, err := s.BeginCoordinationDispatch(t.Context(), w.ID, domain.SessionModeTUI, "launch", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if tc.phase == "running" {
			if err := s.AcceptCoordinationChatTurn(t.Context(), w.ID, "turn", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if tc.phase == "finished" {
			if err := s.FinishCoordinationWork(t.Context(), w.ID, tc.outcome, "done", "", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if tc.wake == "dispatching" {
			if ok, err := s.BeginCoordinationWake(t.Context(), w.ID, time.Now()); err != nil || !ok {
				t.Fatal(ok, err)
			}
		} else if tc.wake != "pending" {
			if err := s.SetCoordinationWakeState(t.Context(), w.ID, tc.wake, "", time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		saved, found, err := s.GetCoordinationWork(t.Context(), w.ID)
		if err != nil || !found || saved.Phase != tc.phase || saved.WakeState != tc.wake {
			t.Fatalf("unexpected outstanding fixture: %+v %v", saved, err)
		}
	}
	rows, err = s.ListTaskAutoMergeWork(t.Context(), lead)
	if err != nil || len(rows) != 7 {
		t.Fatalf("outstanding work lost behind history: %d %v", len(rows), err)
	}
	for _, w := range rows {
		if strings.HasPrefix(w.ID, "history-") {
			t.Fatalf("settled history returned: %s", w.ID)
		}
	}
}

func TestTaskAutoMergeParkedRetiredCallbacksDoNotConsumeBound(t *testing.T) {
	s := newTestStore(t)
	lead := coordinationCallerFixture(t, s, "retired-callbacks")
	childRec := sampleRecord("retired-callbacks")
	childRec.TaskParentID = lead
	child, err := s.CreateSession(t.Context(), childRec)
	if err != nil {
		t.Fatal(err)
	}
	for n := range 1001 {
		w := coordinatedRequest(fmt.Sprintf("parked-%d", n), child.ID, lead)
		if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
			t.Fatal(err)
		}
		if err := s.FinishCoordinationWork(t.Context(), w.ID, "completed", "done", "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	outstanding := coordinatedRequest("unfinished", child.ID, lead)
	if _, _, err := s.ReserveCoordinationWork(t.Context(), outstanding); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskAgentState(t.Context(), child.ID, false, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, err := s.ListTaskAutoMergeWork(t.Context(), lead)
	if err != nil || len(rows) != 1 || rows[0].ID != outstanding.ID {
		t.Fatalf("parked callbacks obscure unfinished work: count=%d err=%v", len(rows), err)
	}
	if err := s.FinishCoordinationWork(t.Context(), outstanding.ID, "delivery_unknown", "", "uncertain", time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListTaskAutoMergeWork(t.Context(), lead)
	if err != nil || len(rows) != 1 || rows[0].ID != outstanding.ID || rows[0].Outcome != "delivery_unknown" {
		t.Fatalf("uncertain delivery lost: count=%d err=%v", len(rows), err)
	}
	// Restoring the caller makes its pending callbacks relevant again, without
	// rewriting or discarding any receipt while it was retired.
	if err := s.SetTaskAgentState(t.Context(), child.ID, false, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	rows, err = s.ListTaskAutoMergeWork(t.Context(), lead)
	if err != nil || len(rows) != 1001 {
		t.Fatalf("restored callbacks missing from bound: %d %v", len(rows), err)
	}
}

package store_test

import (
	"errors"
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
	queued, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, Harness: domain.HarnessOpenCode, ClientRequestID: "work:queue-lead-" + item.ID, AutoMergeEnabled: true, CreatedAt: time.Now(), UpdatedAt: time.Now()})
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

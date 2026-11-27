package store_test

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestWorkQueueCategorySurvivesRestartAndWorkflow(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := domain.ProjectID("categories")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: string(p), Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), p, "lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	item := queueItem(t, s, p, "legacy", "lane")
	if item.Category != "other" {
		t.Fatal("missing default", item)
	}
	for _, category := range []string{"feature", "bug", "chore", "other"} {
		item.Category = category
		if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
			t.Fatal(err)
		}
		item = readQueueItem(t, s, item.ID)
		if item.Category != category {
			t.Fatal("edit lost category", item)
		}
	}
	item.Category = "bug"
	if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	item = readQueueItem(t, s, item.ID)
	if item.Category != "bug" {
		t.Fatal("restart lost category", item)
	}
	rows, err := s.ListWorkQueueItems(t.Context(), p)
	if err != nil || len(rows) != 1 || rows[0].Category != "bug" {
		t.Fatal("list lost category", rows, err)
	}
	enableQueue(t, s, p)
	claimed, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "dispatch", time.Now())
	if err != nil || !ok || claimed.Category != "bug" {
		t.Fatal("claim lost category", claimed, err)
	}
	claimed.State, claimed.Phase, claimed.Outcome = "completed", "completed", "completed"
	now := time.Now()
	claimed.CompletedAt = &now
	updateQueueItem(t, s, claimed)
	if item := readQueueItem(t, s, item.ID); item.Category != "bug" {
		t.Fatal("completion lost category", item)
	}
}

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestWorkQueueLanePauseSurvivesRestartAndQueueStart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	p := domain.ProjectID("p")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: string(p), Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), p, "lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, p, "pending", "lane")
	if err := s.SetWorkQueueLanePaused(t.Context(), p, "lane", true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	lanes, err := s.ListWorkQueueLanes(t.Context(), p)
	if err != nil || len(lanes) != 1 || !lanes[0].Paused {
		t.Fatal("lane pause lost on restart", lanes, err)
	}
	enableQueue(t, s, p)
	if _, claimed, err := s.ClaimWorkQueueItem(t.Context(), p, "held", "held", time.Now()); err != nil || claimed {
		t.Fatal("starting queue admitted paused lane", claimed, err)
	}
	for _, scope := range []struct {
		project domain.ProjectID
		lane    string
	}{{"other", "lane"}, {p, "missing"}} {
		if err := s.SetWorkQueueLanePaused(t.Context(), scope.project, scope.lane, false); !errors.Is(err, domain.ErrWorkQueueConflict) {
			t.Fatal("unscoped lane mutation", scope, err)
		}
	}
	if err := s.SetWorkQueueLanePaused(t.Context(), p, "lane", false); err != nil {
		t.Fatal(err)
	}
	if item, claimed, err := s.ClaimWorkQueueItem(t.Context(), p, "resumed", "resumed", time.Now()); err != nil || !claimed || item.ID != "pending" {
		t.Fatal("resumed lane did not admit work", item, claimed, err)
	}
}

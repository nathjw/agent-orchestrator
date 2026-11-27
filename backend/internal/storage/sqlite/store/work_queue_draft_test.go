package store_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func TestWorkQueueDraftSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := domain.ProjectID("durable-draft")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: string(p), Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), p, "lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	i, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: "draft", CreationHash: "hash", ProjectID: p, LaneID: "lane", Draft: true, Prompt: "Saved draft", Settings: queueSettings(), CreatedAt: time.Now()})
	if err != nil || !i.Draft {
		t.Fatal("save draft", i, err)
	}
	enableQueue(t, s, p)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if i := readQueueItem(t, s, "draft"); !i.Draft || i.State != "pending" {
		t.Fatal("lost draft on restart", i)
	}
	if _, claimed, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "dispatch", time.Now()); err != nil || claimed {
		t.Fatal("restarted queue claimed draft", claimed, err)
	}
}

func TestWorkQueueDraftEditRacesAdmission(t *testing.T) {
	for range 8 {
		s, p := queueFixture(t)
		i := queueItem(t, s, p, "racing", "lane-a")
		enableQueue(t, s, p)
		var wg sync.WaitGroup
		wg.Add(2)
		gate := make(chan struct{})
		var editErr, claimErr error
		var claimed bool
		go func() {
			defer wg.Done()
			<-gate
			i.Draft = true
			editErr = s.EditWorkQueueItem(t.Context(), i)
		}()
		go func() {
			defer wg.Done()
			<-gate
			_, claimed, claimErr = s.ClaimWorkQueueItem(t.Context(), p, "attempt", "dispatch", time.Now())
		}()
		close(gate)
		wg.Wait()
		if claimErr != nil {
			t.Fatal(claimErr)
		}
		current := readQueueItem(t, s, i.ID)
		if claimed {
			if !errors.Is(editErr, domain.ErrWorkQueueConflict) || current.Draft || current.State != "in_progress" {
				t.Fatal("claim failed to fence draft edit", current, editErr)
			}
		} else if editErr != nil || !current.Draft || current.State != "pending" {
			t.Fatal("draft edit failed to fence claim", current, editErr)
		}
	}
}

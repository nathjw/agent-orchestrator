package store_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func setDependencies(t *testing.T, s *sqlite.Store, id string, dependencies ...string) {
	t.Helper()
	item := readQueueItem(t, s, id)
	item.DependencyIDs = dependencies
	if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
}

func TestWorkQueueDependenciesSkipBlockedHeadsAcrossLanes(t *testing.T) {
	s, p := queueFixture(t)
	if _, err := s.CreateWorkQueueLane(t.Context(), domain.WorkQueueLane{ID: "lane-b", ProjectID: p, Name: "Other", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, p, "blocked", "lane-a")
	draft := queueItem(t, s, p, "draft", "lane-a")
	draft.Draft = true
	if err := s.EditWorkQueueItem(t.Context(), draft); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, p, "ready", "lane-a")
	prerequisite := queueItem(t, s, p, "prerequisite", "lane-b")
	// Pausing the prerequisite lane must not prevent independent work in lane A.
	if err := s.SetWorkQueueLanePaused(t.Context(), p, "lane-b", true); err != nil {
		t.Fatal(err)
	}
	setDependencies(t, s, "blocked", prerequisite.ID, "ready")
	enableQueue(t, s, p)
	first, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "one", "dispatch-one", time.Now())
	if err != nil || !ok || first.ID != "ready" {
		t.Fatalf("claim ready behind blocked head and draft: %+v %v %v", first, ok, err)
	}
	finish := func(id, outcome string) {
		item := readQueueItem(t, s, id)
		now := time.Now()
		item.State = "completed"
		item.Phase = "completed"
		item.Outcome = outcome
		item.CompletedAt = &now
		updateQueueItem(t, s, item)
	}
	finish("ready", "completed")
	if _, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "two", "dispatch-two", time.Now()); err != nil || ok {
		t.Fatalf("unfinished cross-lane dependency admitted: %v %v", ok, err)
	}
	finish("prerequisite", "completed")
	next, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "three", "dispatch-three", time.Now())
	if err != nil || !ok || next.ID != "blocked" {
		t.Fatalf("completion did not release blocked head: %+v %v %v", next, ok, err)
	}
	saved := readQueueItem(t, s, "blocked")
	if len(saved.Dependencies) != 2 || saved.Dependencies[0].State != "completed" {
		t.Fatalf("relations not retained: %+v", saved.Dependencies)
	}
}

func TestWorkQueueDependenciesCancelledDoesNotComplete(t *testing.T) {
	s, p := queueFixture(t)
	queueItem(t, s, p, "dependent", "lane-a")
	prerequisite := queueItem(t, s, p, "cancelled", "lane-a")
	setDependencies(t, s, "dependent", prerequisite.ID)
	prerequisite.State = "completed"
	prerequisite.Phase = "completed"
	prerequisite.Outcome = "cancelled"
	now := time.Now()
	prerequisite.CompletedAt = &now
	updateQueueItem(t, s, prerequisite)
	enableQueue(t, s, p)
	if _, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "one", "dispatch", time.Now()); err != nil || ok {
		t.Fatalf("cancelled dependency admitted: %v %v", ok, err)
	}
}

func TestWorkQueueDependenciesValidationAndRelations(t *testing.T) {
	s, p := queueFixture(t)
	a := queueItem(t, s, p, "a", "lane-a")
	queueItem(t, s, p, "b", "lane-a")
	queueItem(t, s, p, "c", "lane-a")
	setDependencies(t, s, "a", "b")
	setDependencies(t, s, "b", "c")
	for _, tt := range []struct {
		id   string
		deps []string
	}{{"c", []string{"a"}}, {"c", []string{"c"}}, {"c", []string{"missing"}}, {"a", []string{"b", "b"}}} {
		item := readQueueItem(t, s, tt.id)
		item.DependencyIDs = tt.deps
		if err := s.EditWorkQueueItem(t.Context(), item); !errors.Is(err, domain.ErrWorkQueueDependency) {
			t.Fatalf("invalid dependencies %v accepted: %v", tt, err)
		}
	}
	if err := s.EditWorkQueueItem(t.Context(), a); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatalf("stale edit: %v", err)
	}
	b := readQueueItem(t, s, "b")
	if len(b.Dependents) != 1 || b.Dependents[0].ID != "a" || len(b.Dependencies) != 1 || b.Dependencies[0].ID != "c" {
		t.Fatalf("wrong relations: %+v", b)
	}
	rows, err := s.ListWorkQueueItems(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range rows {
		if item.ID == "b" && (len(item.Dependents) != 1 || len(item.Dependencies) != 1) {
			t.Fatalf("list missing relations: %+v", item)
		}
	}
	if err := s.DeleteWorkQueueItem(t.Context(), p, "b", b.Revision); !errors.Is(err, domain.ErrWorkQueueItemRequired) {
		t.Fatalf("deleted referenced item: %v", err)
	}
	setDependencies(t, s, "a")
	if err := s.DeleteWorkQueueItem(t.Context(), p, "b", b.Revision); err != nil {
		t.Fatal(err)
	}
	if c := readQueueItem(t, s, "c"); len(c.Dependents) != 0 {
		t.Fatalf("deleted edge retained: %+v", c)
	}
}

func TestWorkQueueDependenciesCreateAndProjectScope(t *testing.T) {
	s, p := queueFixture(t)
	queueItem(t, s, p, "dependency", "lane-a")
	input := domain.WorkQueueItem{ID: "new", CreationHash: "hash", ProjectID: p, LaneID: "lane-a", Prompt: "new item", Settings: queueSettings(), DependencyIDs: []string{"dependency"}, CreatedAt: time.Now()}
	created, err := s.CreateWorkQueueItem(t.Context(), input)
	if err != nil || len(created.Dependencies) != 1 {
		t.Fatalf("create: %+v %v", created, err)
	}
	replay, err := s.CreateWorkQueueItem(t.Context(), input)
	if err != nil || len(replay.DependencyIDs) != 1 {
		t.Fatalf("retry: %+v %v", replay, err)
	}
	other := domain.ProjectID("other")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: string(other), Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), other, "other-lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, other, "foreign", "other-lane")
	input.ID = "invalid"
	input.DependencyIDs = []string{"foreign"}
	if _, err := s.CreateWorkQueueItem(t.Context(), input); !errors.Is(err, domain.ErrWorkQueueDependency) {
		t.Fatalf("cross-project dependency: %v", err)
	}
	if _, found, err := s.GetWorkQueueItem(t.Context(), "invalid"); err != nil || found {
		t.Fatalf("failed create not rolled back: %v %v", found, err)
	}
}

func TestWorkQueueDependenciesConcurrentOpposingEdges(t *testing.T) {
	s, p := queueFixture(t)
	a := queueItem(t, s, p, "a", "lane-a")
	b := queueItem(t, s, p, "b", "lane-a")
	a.DependencyIDs = []string{"b"}
	b.DependencyIDs = []string{"a"}
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, item := range []domain.WorkQueueItem{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- s.EditWorkQueueItem(t.Context(), item) }()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		if err == nil {
			accepted++
		} else if !errors.Is(err, domain.ErrWorkQueueDependency) {
			t.Fatal(err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted %d opposing edges", accepted)
	}
}

func TestWorkQueueDependencyDeletionConflictPrecedence(t *testing.T) {
	for _, state := range []string{"pending", "in_progress", "completed"} {
		t.Run(state, func(t *testing.T) {
			s, p := queueFixture(t)
			item := queueItem(t, s, p, "prerequisite", "lane-a")
			queueItem(t, s, p, "dependent", "lane-a")
			setDependencies(t, s, "dependent", item.ID)
			if state != "pending" {
				item.State = state
				item.Phase = "running"
				if state == "completed" {
					item.Phase = "completed"
					item.Outcome = "completed"
					now := time.Now()
					item.CompletedAt = &now
				}
				updateQueueItem(t, s, item)
				item = readQueueItem(t, s, item.ID)
			}
			if err := s.DeleteWorkQueueItem(t.Context(), "another-project", item.ID, item.Revision); !errors.Is(err, domain.ErrWorkQueueConflict) {
				t.Fatalf("wrong project exposed dependency: %v", err)
			}
			want := domain.ErrWorkQueueConflict
			if state == "pending" {
				want = domain.ErrWorkQueueItemRequired
			}
			if err := s.DeleteWorkQueueItem(t.Context(), p, item.ID, item.Revision); !errors.Is(err, want) {
				t.Fatalf("state %s: got %v, want %v", state, err, want)
			}
		})
	}
}

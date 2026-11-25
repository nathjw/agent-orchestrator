package store_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func queueSettings() domain.WorkQueueSettings {
	return domain.WorkQueueSettings{Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat, TaskAgents: []domain.AgentPreset{}}
}
func queueFixture(t *testing.T) (*sqlite.Store, domain.ProjectID) {
	t.Helper()
	s := newTestStore(t)
	p := domain.ProjectID("queue-project")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: string(p), Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), p, "lane-a", time.Now()); err != nil {
		t.Fatal(err)
	}
	return s, p
}
func queueItem(t *testing.T, s *sqlite.Store, p domain.ProjectID, id, lane string) domain.WorkQueueItem {
	t.Helper()
	i, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: id, CreationHash: "hash-" + id, ProjectID: p, LaneID: lane, Prompt: "Review the change", Settings: queueSettings(), CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return i
}
func readQueueItem(t *testing.T, s *sqlite.Store, id string) domain.WorkQueueItem {
	t.Helper()
	i, found, err := s.GetWorkQueueItem(t.Context(), id)
	if err != nil || !found {
		t.Fatalf("read %s: %v %v", id, found, err)
	}
	return i
}
func updateQueueItem(t *testing.T, s *sqlite.Store, i domain.WorkQueueItem) {
	t.Helper()
	i.UpdatedAt = time.Now()
	if err := s.UpdateWorkQueueItem(t.Context(), i); err != nil {
		t.Fatal(err)
	}
}
func enableQueue(t *testing.T, s *sqlite.Store, p domain.ProjectID) {
	t.Helper()
	q, _, _ := s.GetWorkQueue(t.Context(), p)
	if _, err := s.SetWorkQueueRunning(t.Context(), p, q.Revision, true, "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestWorkQueueClaimsSerializeStartupAndLanes(t *testing.T) {
	s, p := queueFixture(t)
	_, err := s.CreateWorkQueueLane(t.Context(), domain.WorkQueueLane{ID: "lane-b", ProjectID: p, Name: "Other", CreatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, p, "a1", "lane-a")
	queueItem(t, s, p, "a2", "lane-a")
	queueItem(t, s, p, "b1", "lane-b")
	if _, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "stopped", "dispatch", time.Now()); err != nil || ok {
		t.Fatal("stopped queue admitted work", err)
	}
	enableQueue(t, s, p)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var claims []domain.WorkQueueItem
	for n := 0; n < 24; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			i, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "dispatch", time.Now())
			if err != nil {
				t.Error(err)
			}
			if ok {
				mu.Lock()
				claims = append(claims, i)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(claims) != 1 {
		t.Fatalf("concurrent startup claims = %d", len(claims))
	}
	first := claims[0]
	if first.ID != "a1" {
		t.Fatal("lane head order lost", first.ID)
	}
	if err := s.DeleteWorkQueueItem(t.Context(), p, first.ID, first.Revision); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("deleted admitted work", err)
	}
	edited := first
	edited.Prompt = "Different brief"
	if err := s.EditWorkQueueItem(t.Context(), edited); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("edited admitted work", err)
	}
	first.Phase = "running"
	first.LeadSessionID = "lead-a"
	updateQueueItem(t, s, first)
	next, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "second", "dispatch2", time.Now())
	if err != nil || !ok || next.ID != "b1" {
		t.Fatalf("parallel lane did not start: %+v %v %v", next, ok, err)
	}
	next.Phase = "running"
	next.LeadSessionID = "lead-b"
	updateQueueItem(t, s, next)
	if _, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "third", "dispatch3", time.Now()); err != nil || ok {
		t.Fatal("occupied lane admitted second item", err)
	}
	first = readQueueItem(t, s, first.ID)
	now := time.Now()
	first.State = "completed"
	first.Phase = "completed"
	first.Outcome = "completed"
	first.CompletedAt = &now
	updateQueueItem(t, s, first)
	next, ok, err = s.ClaimWorkQueueItem(t.Context(), p, "third", "dispatch3", time.Now())
	if err != nil || !ok || next.ID != "a2" {
		t.Fatalf("completed lane failed to advance: %+v %v %v", next, ok, err)
	}
}
func TestWorkQueuePendingEditsReplaysOrderingAndScope(t *testing.T) {
	s, p := queueFixture(t)
	a := queueItem(t, s, p, "one", "lane-a")
	b := queueItem(t, s, p, "two", "lane-a")
	replay, err := s.CreateWorkQueueItem(t.Context(), a)
	if err != nil || replay.ID != a.ID {
		t.Fatal("create replay", err)
	}
	a.CreationHash = "conflict"
	if _, err := s.CreateWorkQueueItem(t.Context(), a); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("conflicting create accepted", err)
	}
	if err := s.MoveWorkQueueItem(t.Context(), p, b.ID, "lane-a", a.ID, b.Revision, time.Now()); err != nil {
		t.Fatal(err)
	}
	b = readQueueItem(t, s, b.ID)
	b.Prompt = "Updated prompt"
	b.Settings.Lead.AgentConfig.Model = "changed-model"
	if err := s.EditWorkQueueItem(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	if err := s.EditWorkQueueItem(t.Context(), b); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("stale edit accepted", err)
	}
	enableQueue(t, s, p)
	next, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "delivery", time.Now())
	if err != nil || !ok || next.ID != b.ID || next.Settings.Lead.AgentConfig.Model != "changed-model" {
		t.Fatal("reorder/settings lost", next, err)
	}
	if err := s.MoveWorkQueueItem(t.Context(), p, b.ID, "lane-a", a.ID, next.Revision, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("moved active work", err)
	}
	if err := s.DeleteWorkQueueLane(t.Context(), p, "lane-a"); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("deleted nonempty/final lane", err)
	}
}
func TestWorkQueueFailedHeadBlocksItsLaneAndRejectsLateWriters(t *testing.T) {
	s, p := queueFixture(t)
	queueItem(t, s, p, "head", "lane-a")
	queueItem(t, s, p, "later", "lane-a")
	enableQueue(t, s, p)
	i, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "delivery", time.Now())
	if err != nil || !ok {
		t.Fatal(err)
	}
	i.State = "pending"
	i.Phase = "pending"
	i.Error = "Harness unavailable"
	updateQueueItem(t, s, i)
	if _, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "second", "delivery2", time.Now()); err != nil || ok {
		t.Fatal("skipped failed head", err)
	}
	q, _, _ := s.GetWorkQueue(t.Context(), p)
	if _, err := s.SetWorkQueueRunning(t.Context(), p, q.Revision, false, q.CompletionRule, time.Now()); err != nil {
		t.Fatal(err)
	}
	q, _, _ = s.GetWorkQueue(t.Context(), p)
	if q.Running || q.Generation != 2 {
		t.Fatal("lost stop/generation", q)
	}
	stale := i
	stale.State = "completed"
	stale.Phase = "completed"
	stale.Outcome = "cancelled"
	now := time.Now()
	stale.CompletedAt = &now
	if err := s.UpdateWorkQueueItem(t.Context(), stale); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("late writer changed request", err)
	}
}

func TestWorkQueueStopAndStartupIdentitySurviveRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := domain.ProjectID("durable")
	if err := s.UpsertProject(t.Context(), domain.ProjectRecord{ID: string(p), Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureWorkQueue(t.Context(), p, "lane", time.Now()); err != nil {
		t.Fatal(err)
	}
	queueItem(t, s, p, "durable-item", "lane")
	enableQueue(t, s, p)
	first, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "stable-attempt", "stable-delivery", time.Now())
	if err != nil || !ok {
		t.Fatal(err)
	}
	q, _, _ := s.GetWorkQueue(t.Context(), p)
	if _, err := s.SetWorkQueueRunning(t.Context(), p, q.Revision, false, "ready", time.Now()); err != nil {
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
	q, ok, err = s.GetWorkQueue(t.Context(), p)
	if err != nil || !ok || q.Running {
		t.Fatal("stop lost on restart", q, err)
	}
	recovered := readQueueItem(t, s, first.ID)
	if recovered.Attempt != "stable-attempt" || recovered.DispatchID != "stable-delivery" || recovered.State != "in_progress" || recovered.Settings.Lead.AgentConfig.Model != "fixture" {
		t.Fatal("lost durable assignment", recovered)
	}
	if _, ok, err := s.ClaimWorkQueueItem(t.Context(), p, "duplicate", "duplicate", time.Now()); err != nil || ok {
		t.Fatal("restart admitted work in stopped queue", err)
	}
}

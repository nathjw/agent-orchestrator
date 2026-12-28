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
	settings := queueSettings()
	settings.TaskType = domain.TaskPlanning
	i, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: id, CreationHash: "hash-" + id, ProjectID: p, LaneID: lane, Prompt: "Review the change", Settings: settings, CreatedAt: time.Now()})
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
	if err := s.MoveWorkQueueItem(t.Context(), p, b.ID, "lane-a", a.ID, "", b.Revision, time.Now()); err != nil {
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
	if err := s.MoveWorkQueueItem(t.Context(), p, b.ID, "lane-a", a.ID, "", next.Revision, time.Now()); !errors.Is(err, domain.ErrWorkQueueConflict) {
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

func TestWorkQueueContinuationPreservesOriginalReceiptAndExactTurn(t *testing.T) {
	s, p := queueFixture(t)
	item := queueItem(t, s, p, "continuation", "lane-a")
	enableQueue(t, s, p)
	lead, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, Harness: domain.HarnessOpenCodeV2, ClientRequestID: "work:queue-lead-" + item.ID, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	original := coordinatedRequest("original", coordinationCallerFixture(t, s, "caller"), lead.ID)
	if _, _, err = s.ReserveCoordinationWork(t.Context(), original); err != nil {
		t.Fatal(err)
	}
	if err = s.AcceptCoordinationChatTurn(t.Context(), original.ID, "old-turn", time.Now()); err != nil {
		t.Fatal(err)
	}
	q, _, _ := s.GetWorkQueue(t.Context(), p)
	if _, err = s.SetWorkQueueRunning(t.Context(), p, q.Revision, false, "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishCoordinationWork(t.Context(), original.ID, "interrupted", "", "paused", time.Now()); err != nil {
		t.Fatal(err)
	}
	w, _, _ := s.GetCoordinationWork(t.Context(), original.ID)
	if w.Phase != "running" {
		t.Fatal("pause prematurely finished child request")
	}
	replacement := coordinatedRequest("replacement", "caller", lead.ID)
	for range 2 {
		if id, err := s.ReserveWorkQueueContinuation(t.Context(), original.ID, item.ID, 3, replacement); err != nil || id != replacement.ID {
			t.Fatal("continuation replay", id, err)
		}
	}
	next, _, _ := s.GetCoordinationWork(t.Context(), replacement.ID)
	if next.WakeState != "unavailable" {
		t.Fatal("internal continuation would send a duplicate wake")
	}
	if err = s.AcceptCoordinationChatTurn(t.Context(), replacement.ID, "new-turn", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.FinishCoordinationWork(t.Context(), replacement.ID, "completed", "continued result", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.ForwardWorkQueueContinuation(t.Context(), original.ID); err != nil {
		t.Fatal(err)
	}
	w, _, _ = s.GetCoordinationWork(t.Context(), original.ID)
	if w.Phase != "finished" || w.TargetTurnID != "new-turn" || w.ResultExcerpt != "continued result" || w.WakeState != "pending" {
		t.Fatalf("wrong forwarded receipt %+v", w)
	}
}

func TestWorkQueueDerivedInputHoldAndPauseSnapshot(t *testing.T) {
	s, p := queueFixture(t)
	item := queueItem(t, s, p, "hold", "lane-a")
	enableQueue(t, s, p)
	_, _, err := s.ClaimWorkQueueItem(t.Context(), p, "attempt", "dispatch", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lead, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, Kind: domain.KindWorker, Harness: domain.HarnessOpenCodeV2, ClientRequestID: "work:queue-lead-" + item.ID, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.CreateSession(t.Context(), domain.SessionRecord{ProjectID: p, TaskParentID: lead.ID, Kind: domain.KindWorker, Harness: domain.HarnessOpenCodeV2, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	q, _, _ := s.GetWorkQueue(t.Context(), p)
	if _, err = s.SetWorkQueueRunning(t.Context(), p, q.Revision, false, "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		rec, _, err := s.GetSession(t.Context(), id)
		if err != nil || !rec.WorkQueueOwned || !rec.ExecutionBlocked() {
			t.Fatalf("paused execution not fenced %s %+v %v", id, rec, err)
		}
		blocked, err := s.TaskAgentInputBlocked(t.Context(), id)
		if err != nil || !blocked {
			t.Fatal("terminal input bypassed queue hold", err)
		}
	}
	pause := domain.WorkQueuePause{Generation: 2, Agents: []domain.SessionID{lead.ID}, Active: []domain.SessionID{lead.ID}, Reviewer: true}
	if err = s.SaveWorkQueuePause(t.Context(), item.ID, 2, pause); err != nil {
		t.Fatal(err)
	}
	if err = s.SaveWorkQueuePause(t.Context(), item.ID, 2, domain.WorkQueuePause{}); err != nil {
		t.Fatal(err)
	}
	got, found, err := s.GetWorkQueuePause(t.Context(), item.ID)
	if err != nil || !found || len(got.Agents) != 1 || !got.Reviewer {
		t.Fatal("stop retry erased captured controllers", got, found, err)
	}
	if err := s.MarkWorkQueuePauseStopped(t.Context(), item.ID, pause.Generation); err != nil {
		t.Fatal(err)
	}
	q, _, _ = s.GetWorkQueue(t.Context(), p)
	if _, err := s.SetWorkQueueRunning(t.Context(), p, q.Revision, true, "ready", time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		if blocked, err := s.TaskAgentInputBlocked(t.Context(), id); err != nil || !blocked {
			t.Fatal("Start released ordinary input before restoration", id, blocked, err)
		}
	}
	if err := s.MarkWorkQueuePauseResuming(t.Context(), item.ID, pause.Generation+1); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("wrong generation released retained shutdown", err)
	}
	if err := s.MarkWorkQueuePauseResuming(t.Context(), item.ID, pause.Generation); err != nil {
		t.Fatal(err)
	}
	for _, id := range []domain.SessionID{lead.ID, child.ID} {
		if blocked, err := s.TaskAgentInputBlocked(t.Context(), id); err != nil || blocked {
			t.Fatal("proof invalidation did not release restoration", id, blocked, err)
		}
	}
}

func TestWorkQueueAutoMergePersistsInFrozenSettingsWithoutChangingLegacyDefaults(t *testing.T) {
	s, p := queueFixture(t)
	legacy := queueItem(t, s, p, "legacy", "lane-a")
	if readQueueItem(t, s, legacy.ID).Settings.AutoMerge {
		t.Fatal("existing work enabled automatic merge")
	}
	settings := queueSettings()
	settings.AutoMerge = true
	item, err := s.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: "automatic", CreationHash: "automatic", ProjectID: p, LaneID: "lane-a", Prompt: "Implement and merge", Settings: settings, CreatedAt: time.Now()})
	if err != nil || !readQueueItem(t, s, item.ID).Settings.AutoMerge {
		t.Fatal("lost automatic merge setting", err)
	}
	item.Settings.AutoMerge = false
	if err := s.EditWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	if readQueueItem(t, s, item.ID).Settings.AutoMerge {
		t.Fatal("pending edit lost")
	}
}

func TestGuardedLaneUpdate(t *testing.T) {
	st, project := queueFixture(t)
	ctx := t.Context()
	original, err := st.CreateWorkQueueLane(ctx, domain.WorkQueueLane{ID: "second", ProjectID: project, Name: "Build", MaxConcurrency: 2, CreatedAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteWorkQueueLane(ctx, project, original.ID); err != nil {
		t.Fatal(err)
	}
	replacement := original
	replacement.CreatedAt = original.CreatedAt.Add(time.Nanosecond)
	if _, err := st.CreateWorkQueueLane(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	seq, err := st.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next := domain.WorkQueueLaneSettings{Name: "Survey", MaxConcurrency: 4}
	if err := st.UpdateWorkQueueLane(ctx, original, next); !errors.Is(err, domain.ErrWorkQueueConflict) {
		t.Fatal("accepted a different incarnation", err)
	}
	if err := st.UpdateWorkQueueLane(ctx, replacement, domain.WorkQueueLaneSettings{Name: "Invalid", MaxConcurrency: 0}); err == nil {
		t.Fatal("invalid concurrency")
	}
	if err := st.UpdateWorkQueueLane(ctx, replacement, domain.WorkQueueLaneSettings{Name: "Lane 1", MaxConcurrency: 3}); err == nil {
		t.Fatal("duplicate name")
	}
	if err := st.UpdateWorkQueueLane(ctx, replacement, next); err != nil {
		t.Fatal(err)
	}
	events, err := st.EventsAfter(ctx, seq, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("expected one committed update, got %d events: %v", len(events), err)
	}
	lanes, err := st.ListWorkQueueLanes(ctx, project)
	if err != nil || len(lanes) != 2 || lanes[1].Name != "Survey" || lanes[1].MaxConcurrency != 4 {
		t.Fatal(lanes, err)
	}
}

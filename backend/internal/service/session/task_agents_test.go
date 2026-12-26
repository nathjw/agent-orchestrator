package session

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func (f *fakeStore) ListTaskAgentSessions(_ context.Context, parent domain.SessionID) ([]domain.SessionRecord, error) {
	var out []domain.SessionRecord
	for _, rec := range f.sessions {
		if rec.TaskParentID == parent {
			out = append(out, rec)
		}
	}
	return out, nil
}

func TestTaskAgentSpawnPreservesNativeForkThroughServiceBoundary(t *testing.T) {
	st := newFakeStore()
	st.projects["p"] = domain.ProjectRecord{ID: "p"}
	st.sessions["p-1"] = domain.SessionRecord{ID: "p-1", ProjectID: "p", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: "/shared/task"}}
	commands := &fakeCommander{}
	svc := &Service{store: st, manager: commands}
	fork := &ports.SpawnFork{SourceSessionID: "p-2", PrepareChat: func(context.Context, ports.ForkTarget) (string, error) { return "copied-native-session", nil }}
	_, _, _, err := svc.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: "p-1", DisplayName: "Fork of review", Kind: domain.KindWorker, Fork: fork})
	if err != nil {
		t.Fatal(err)
	}
	if !commands.spawned || commands.spawnedCfg.Fork != fork || commands.spawnedCfg.TaskParentID != "p-1" {
		t.Fatalf("service dropped sibling fork context before manager: %+v", commands.spawnedCfg)
	}
}

func TestTaskAgentsAreListedUnderTheirParentInsteadOfRootListsOrArchiveCounts(t *testing.T) {
	st := newFakeStore()
	st.sessions["p-1"] = domain.SessionRecord{ID: "p-1", ProjectID: "p", Kind: domain.KindWorker}
	st.sessions["p-2"] = domain.SessionRecord{ID: "p-2", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "p-1", DisplayName: "First review"}
	st.sessions["p-3"] = domain.SessionRecord{ID: "p-3", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "p-1", TaskAgentArchived: true, TaskAgentLocked: true}
	st.sessions["p-4"] = domain.SessionRecord{ID: "p-4", ProjectID: "p", Kind: domain.KindWorker, IsTerminated: true}
	svc := &Service{store: st}
	active := true
	page, err := svc.ListPage(context.Background(), ListFilter{Active: &active})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Sessions) != 1 || page.Sessions[0].ID != "p-1" || page.Archived.Total != 1 {
		t.Fatalf("root tasks/archive count include extra agents: %+v", page)
	}
	agents, err := svc.TaskAgents(context.Background(), "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(agents) != 2 {
		t.Fatalf("task agent roster lost archived history: %+v", agents)
	}
}

func TestTaskAgentProjectTeardownStopsExtrasBeforeTheirParents(t *testing.T) {
	st := newFakeStore()
	st.sessions["p-1"] = domain.SessionRecord{ID: "p-1", ProjectID: "p", Kind: domain.KindWorker}
	st.sessions["p-2"] = domain.SessionRecord{ID: "p-2", ProjectID: "p", Kind: domain.KindTaskAgent, TaskParentID: "p-1"}
	commands := &fakeCommander{}
	svc := &Service{store: st, manager: commands}
	if err := svc.TeardownProject(context.Background(), "p"); err != nil {
		t.Fatal(err)
	}
	if len(commands.killed) != 2 || commands.killed[0] != "p-2" || commands.killed[1] != "p-1" {
		t.Fatalf("teardown raced parent and child: %v", commands.killed)
	}
}

func TestStandaloneSessionAgentsSpawnAndStayUnderTheirParent(t *testing.T) {
	st := newFakeStore()
	st.sessions["standalone-1"] = domain.SessionRecord{ID: "standalone-1", Kind: domain.KindWorker, Metadata: domain.SessionMetadata{WorkspacePath: "/shared/session"}}
	st.sessions["standalone-2"] = domain.SessionRecord{ID: "standalone-2", Kind: domain.KindTaskAgent, TaskParentID: "standalone-1"}
	st.sessions["standalone-3"] = domain.SessionRecord{ID: "standalone-3", Kind: domain.KindTaskAgent, TaskParentID: "standalone-1", TaskAgentArchived: true}
	st.sessions["standalone-4"] = domain.SessionRecord{ID: "standalone-4", Kind: domain.KindWorker}
	st.sessions["standalone-5"] = domain.SessionRecord{ID: "standalone-5", Kind: domain.KindTaskAgent, TaskParentID: "standalone-4"}
	commands := &fakeCommander{}
	svc := &Service{store: st, manager: commands}
	_, _, _, err := svc.Spawn(t.Context(), ports.SpawnConfig{TaskParentID: "standalone-1", DisplayName: "Another tab", Harness: domain.HarnessCodex})
	if err != nil {
		t.Fatal(err)
	}
	if commands.spawnedCfg.ProjectID != "" || commands.spawnedCfg.TaskParentID != "standalone-1" {
		t.Fatalf("lost standalone parent: %+v", commands.spawnedCfg)
	}
	agents, err := svc.TaskAgents(t.Context(), "standalone-1")
	if err != nil || len(agents) != 2 {
		t.Fatalf("standalone roster = %+v, %v", agents, err)
	}
	for _, agent := range agents {
		if agent.TaskParentID != "standalone-1" {
			t.Fatalf("roster includes another parent's agent: %+v", agent)
		}
	}
	page, err := svc.ListPage(t.Context(), ListFilter{})
	if err != nil || len(page.Sessions) != 2 {
		t.Fatalf("root sessions include extra tabs: %+v, %v", page, err)
	}
	if _, err := svc.TaskAgents(t.Context(), "standalone-2"); err == nil {
		t.Fatal("nested agent roster accepted")
	}
}

// A chat polls its roster even when the task has no additional agents.
func BenchmarkTaskAgentRoster(b *testing.B) {
	store := sqlitetest.MustOpen(b)
	dir := b.TempDir()
	now := time.Now().UTC()
	if err := store.UpsertProject(b.Context(), domain.ProjectRecord{ID: "project", Path: dir, RegisteredAt: now}); err != nil {
		b.Fatal(err)
	}
	create := func(parent domain.SessionID) domain.SessionID {
		kind := domain.KindWorker
		if parent != "" {
			kind = domain.KindTaskAgent
		}
		rec, err := store.CreateSession(b.Context(), domain.SessionRecord{
			ProjectID: "project", Kind: kind, TaskParentID: parent, Harness: domain.HarnessCodex,
			Metadata: domain.SessionMetadata{WorkspacePath: dir},
			Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			b.Fatal(err)
		}
		return rec.ID
	}
	task := create("")
	for range 499 {
		create("")
	}
	svc := NewWithDeps(Deps{Store: store, DataDir: dir})
	for _, agents := range []int{0, 4} {
		for range agents {
			create(task)
		}
		b.Run(fmt.Sprintf("%d-agents", agents), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, err := svc.TaskAgents(b.Context(), task)
				if err != nil || len(rows) != agents {
					b.Fatalf("roster length %d, err %v", len(rows), err)
				}
			}
		})
	}
}

func TestAndroidInteractionStateOnDetailAndRoster(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	dir := t.TempDir()
	now := time.Now().UTC()
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "park", Path: dir, RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	create := func(parent domain.SessionID) domain.SessionID {
		kind := domain.KindWorker
		if parent != "" {
			kind = domain.KindTaskAgent
		}
		row, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "park", Kind: kind, Mode: domain.SessionModeChat,
			TaskParentID: parent, Harness: domain.HarnessCodex, Metadata: domain.SessionMetadata{WorkspacePath: dir},
			Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
		if err != nil {
			t.Fatal(err)
		}
		return row.ID
	}
	lead := create("")
	child := create(lead)
	svc := NewWithDeps(Deps{Store: st, DataDir: dir})
	check := func(want string) {
		t.Helper()
		for _, id := range []domain.SessionID{lead, child} {
			row, err := svc.Get(t.Context(), id)
			if err != nil || row.InteractionState != want {
				t.Fatalf("%s: state %q want %s, %v", id, row.InteractionState, want, err)
			}
		}
		agents, err := svc.TaskAgents(t.Context(), lead)
		if err != nil || len(agents) != 1 || agents[0].InteractionState != want {
			t.Fatalf("roster: want %s, %v", want, err)
		}
	}
	check("available")
	_, err := st.ReserveCooperativePause(t.Context(), domain.CooperativePause{ID: "pause", CallerSessionID: create(""), TargetSessionID: lead, Checkpoint: "ready", CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	check("checkpoint")
}

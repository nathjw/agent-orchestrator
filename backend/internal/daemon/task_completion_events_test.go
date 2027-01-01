package daemon

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// The provider is a fixture. Task admission, stop receipts, database restart,
// observer ticks, scheduler claims, session launches and Chat turns are real.
func TestAutomationTaskCompletionDaemon(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st, err := sqlitetest.Open(dir)
	require.NoError(t, err)
	defer func() {
		if st != nil {
			require.NoError(t, st.Close())
		}
	}()
	sessions := standaloneSessions(st, dir, scheduledDriver{})
	require.NoError(t, sessions.manager.ReconcileBackground(ctx))
	// Stop the observer before subscribing. There is no baseline tick before
	// the first task completes, and no client driving the restarted daemon.
	boot, cancel := context.WithCancel(ctx)
	svc, done := startAutomations(boot, "test", st, sessions.Service, automations.Config{Logger: slog.Default()}, nil, sessions.manager)
	cancel()
	<-done
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: now}))
	catalog, err := svc.EventCatalog(ctx)
	require.NoError(t, err)
	var spec domain.EventSource
	for _, entry := range catalog {
		if entry.Source.ID == domain.TaskCompletionSource && entry.Source.Scope == "demo" {
			spec = entry.Source
		}
	}
	require.NotEmpty(t, spec.Permission)
	input := standaloneInput()
	input.RRule, input.Timezone = "", ""
	input.Trigger = &domain.AutomationTrigger{Kind: "event", Source: spec.ID, Scope: spec.Scope, Permission: spec.Permission, Match: "all", Filters: []domain.EventPredicate{
		{Field: "taskType", Operator: "equals", Value: domain.EventValue{Text: new("implementation")}},
	}}
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	decisions, err := svc.PreviewEvents(*a.Trigger, a.ID, spec.Examples)
	require.NoError(t, err)
	require.Equal(t, []domain.EventDecision{{Matched: true, Reason: "matched"}, {Reason: "filter"}, {Reason: "origin"}}, decisions)

	seed := domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeTUI,
		Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()},
		Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now}
	create := func(rec domain.SessionRecord) domain.SessionID {
		t.Helper()
		saved, err := st.CreateSession(ctx, rec)
		require.NoError(t, err)
		return saved.ID
	}
	get := func(id domain.SessionID) domain.TaskWorkflow {
		t.Helper()
		task, ok, err := st.GetTaskWorkflow(ctx, id)
		require.NoError(t, err)
		require.True(t, ok)
		return task
	}
	command := func(id domain.SessionID, cmd domain.TaskCommand, key string) domain.TaskWorkflow {
		t.Helper()
		req := taskworkflow.Request{TaskID: id, RequestID: key, Command: cmd, ExpectedRevision: get(id).Revision, Reason: "accepted"}
		result, err := sessions.manager.ApplyTaskCommand(ctx, req)
		require.NoError(t, err)
		replay, err := sessions.manager.ApplyTaskCommand(ctx, req)
		require.NoError(t, err)
		require.Equal(t, result.Epoch, replay.Epoch)
		return result
	}
	task := create(seed)
	child := seed
	child.TaskParentID = task
	childID := create(child)
	_, err = sessions.manager.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: childID, Command: domain.TaskComplete})
	require.ErrorIs(t, err, domain.ErrTaskAgentReadOnly)
	command(create(seed), domain.TaskStopAndArchive, "archive-only")
	db, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer db.Close()
	// Fail the final operation receipt after both lifecycle and journal writes.
	_, err = db.ExecContext(ctx, `CREATE TRIGGER fail_success BEFORE UPDATE OF phase ON task_operations WHEN NEW.phase='succeeded'
        BEGIN SELECT RAISE(ABORT,'fixture rollback'); END`)
	require.NoError(t, err)
	req := taskworkflow.Request{TaskID: task, Command: domain.TaskComplete, Reason: "accepted", RequestID: "accept", ExpectedRevision: get(task).Revision}
	_, err = sessions.manager.ApplyTaskCommand(ctx, req)
	require.ErrorContains(t, err, "fixture rollback")
	require.Equal(t, domain.TaskOpen, get(task).Lifecycle)
	head, err := st.TaskCompletionHead(ctx, "demo")
	require.NoError(t, err)
	require.Zero(t, head)
	_, err = db.ExecContext(ctx, "DROP TRIGGER fail_success")
	require.NoError(t, err)
	require.NoError(t, db.Close())
	first, err := sessions.manager.ApplyTaskCommand(ctx, req)
	require.NoError(t, err)
	require.Equal(t, domain.TaskCompleted, first.Lifecycle)
	command(task, domain.TaskComplete, "noop")
	command(task, domain.TaskArchive, "archive")
	restored := command(task, domain.TaskRestore, "restore")
	require.Equal(t, domain.TaskCompleted, restored.Lifecycle)
	command(task, domain.TaskReopen, "reopen")
	second := command(task, domain.TaskComplete, "second")
	require.EqualValues(t, 3, second.Epoch)

	// An ordinary root spawned from a detached scheduler-owned session
	// must be ineligible even for an unrelated definition.
	origin := seed
	origin.AutomationLaunchCompleted = true
	parent := create(origin)
	_, _, err = st.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: "descendant", CallerSessionID: parent, Operation: "spawn", RequestHash: "hash", PayloadJSON: "{}", CreatedAt: now})
	require.NoError(t, err)
	descendant := seed
	descendant.ClientRequestID, descendant.ClientRequestHash = "work:descendant", "hash"
	command(create(descendant), domain.TaskComplete, "skip")
	rows, err := st.TaskCompletionEvents(ctx, "demo", 0, 10)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	require.True(t, rows[2].AutomationOrigin)
	input.RequestID = "late"
	late, err := svc.Create(ctx, input)
	require.NoError(t, err)

	require.NoError(t, st.Close())
	st, err = sqlite.OpenPreMigrated(dir)
	require.NoError(t, err)
	launched := make(chan ports.ChatStartConfig, 4)
	sessions = standaloneSessions(st, dir, scheduledDriver{generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		launched <- c
		return "done", nil
	}})
	live, stop := context.WithCancel(ctx)
	svc, done = startAutomations(live, "test", st, sessions.Service, automations.Config{Logger: slog.Default(), Tick: 10 * time.Millisecond}, nil, sessions.manager)
	defer func() { stop(); <-done }()
	for _, epoch := range []string{"1", "3"} {
		select {
		case cfg := <-launched:
			rec, found, err := st.GetSession(ctx, cfg.SessionID)
			require.NoError(t, err)
			require.True(t, found && rec.AutomationInvocation)
			require.Empty(t, rec.ProjectID)
			require.Eventually(t, func() bool {
				run, ok, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
				return err == nil && ok && run.Status == domain.AutomationRunCompleted
			}, 3*time.Second, 10*time.Millisecond)
			detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, err)
			require.EqualValues(t, 1, detail.Run.AttemptCount)
			require.Equal(t, "event", detail.Run.Source)
			require.NotNil(t, detail.Turn)
			require.NotNil(t, detail.Run.Event)
			require.Equal(t, string(task)+":"+epoch, detail.Run.Event.ID)
			require.Contains(t, detail.Turn.Brief, "ao://sessions/demo/"+string(task))
		case <-time.After(4 * time.Second):
			t.Fatal("missing completion launch for epoch " + epoch)
		}
	}
	checks, _, err := svc.Checks(ctx, a.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 3)
	require.Equal(t, "origin", checks[0].Reason)
	require.Empty(t, checks[0].RunID)
	for _, check := range checks[1:] {
		require.Equal(t, "matched", check.Reason)
		require.NotEmpty(t, check.RunID)
	}
	checks, _, err = svc.Checks(ctx, late.ID, 0, 10)
	require.NoError(t, err)
	require.Empty(t, checks)
	rows, err = st.TaskCompletionEvents(ctx, "demo", 0, 10)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.Empty(t, launched)
}

func TestAutomationTaskCompletionDirectSpawn(t *testing.T) {
	testAutomationSpawnOrigin(t, false)
}

func TestAutomationTaskCompletionForkBeforeLineageWrite(t *testing.T) {
	testAutomationSpawnOrigin(t, true)
}

func testAutomationSpawnOrigin(t *testing.T, fork bool) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{generate: func(context.Context, ports.ChatStartConfig, string) (string, error) { return "done", nil }})
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	// A project automation's ordinary worker is allowed to spawn another root.
	seed := domain.SessionRecord{Kind: domain.KindWorker, ProjectID: "p", CreatedAt: now, UpdatedAt: now, AutomationLaunchCompleted: true}
	owner, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	_, _, err = st.ReserveCoordinationWork(ctx, domain.CoordinationWork{ID: "worker", CallerSessionID: owner.ID, Operation: "spawn", RequestHash: "hash", PayloadJSON: "{}", CreatedAt: now})
	require.NoError(t, err)
	seed.AutomationLaunchCompleted = false
	seed.ClientRequestID, seed.ClientRequestHash = "work:worker", "hash"
	worker, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	reader := automations.TaskCompletions{Store: st, Scope: domain.StandaloneTaskScope}
	spec := reader.Describe()
	svc := automation.New(automation.Deps{Store: st, Agents: sessions.manager, Spawner: sessions, Readers: []automation.EventReader{reader}})
	input := standaloneInput()
	input.RRule, input.Timezone = "", ""
	input.Trigger = &domain.AutomationTrigger{Kind: "event", Scope: spec.Scope, Source: spec.ID, Permission: spec.Permission, Match: "all"}
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	cfg := ports.SpawnConfig{Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex, RequestedMode: domain.SessionModeChat}
	if fork {
		cfg.Fork = &ports.SpawnFork{SourceSessionID: worker.ID, StartPoint: "abc"}
	} else {
		// ao spawn --notify none goes through Spawn without a coordination request.
		cfg.ParentSessionID = worker.ID
	}
	child, _, _, err := sessions.Spawn(ctx, cfg)
	require.NoError(t, err)
	if fork {
		// Simulate interruption after Spawn but before ForkTurn records lineage.
		_, found, err := st.GetSessionFork(ctx, child.ID)
		require.NoError(t, err)
		require.False(t, found)
	}
	require.NoError(t, sessions.runtime.StopTaskChat(ctx, child.ID))
	task, ok, err := st.GetTaskWorkflow(ctx, child.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, child.ID, task.TaskID)
	_, err = sessions.manager.ApplyTaskCommand(ctx, taskworkflow.Request{TaskID: child.ID, Command: domain.TaskComplete, Reason: "accepted", RequestID: "accept", ExpectedRevision: task.Revision})
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, now))
	checks, _, err := svc.Checks(ctx, a.ID, 0, 10)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Equal(t, "origin", checks[0].Reason)
	require.Empty(t, checks[0].RunID)
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Empty(t, runs.Items)
}

package workflow

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
)

// Exercise disk state from immediately before 06A. The series changed
// admissions without changing the schema. Pin the migration ceiling anyway.
func TestImplementationDirectUpgrade(t *testing.T) {
	const before06A = 20261226170901586
	ctx, dir := t.Context(), t.TempDir()
	openDB := func(dir string) *sql.DB {
		db, err := sql.Open("sqlite", filepath.Join(dir, "ao.db")+"?_pragma=foreign_keys(1)")
		must(t, err)
		t.Cleanup(func() { must(t, db.Close()) })
		return db
	}
	db := openDB(dir)
	migrations, err := goose.NewProvider(goose.DialectSQLite3, db, os.DirFS("../../storage/sqlite/migrations"))
	must(t, err)
	_, err = migrations.UpTo(ctx, before06A)
	must(t, err)
	seed, err := os.ReadFile("testdata/pre-cutover.sql")
	must(t, err)
	_, err = db.ExecContext(ctx, string(seed))
	must(t, err)
	must(t, db.Close())

	// Pin a real published copy and its checkpoint through the same catalogue
	// and engine APIs available on the starting schema.
	h := &harness{T: t, ctx: ctx, dir: dir, now: time.Now().UTC()}
	h.openStore(sqlite.Open)
	t.Cleanup(func() { must(t, h.Store.Close()) })
	publishPilotCopy(h, pilotCopy)
	_, launch, err := h.Store.ResolveRootWorkflow(ctx, "project", domain.KindWorker, "", flow.Selection{Ref: pilotCopy, Harness: "codex"})
	must(t, err)
	custom, err := h.Store.CreateSession(ctx, domain.SessionRecord{WorkflowRef: pilotCopy, WorkflowLaunch: launch, Kind: domain.KindWorker, ProjectID: "project", Harness: domain.HarnessCodex, CreatedAt: h.now, UpdatedAt: h.now, Activity: domain.Activity{State: domain.ActivityIdle}})
	must(t, err)
	h.id.Root = custom.ID
	must(t, h.Store.ProvisionWorkflow(ctx, custom.ID, "", false))
	advanceLive(h, liveHost(h, &observedSessions{current: domain.Session{SessionRecord: custom}}, &reactionSink{}, &nativeLauncher{}))
	pinned, view := h.id, h.view()
	must(t, h.Store.Close())
	backup := t.TempDir()
	must(t, os.CopyFS(backup, os.DirFS(dir)))
	h.openStore(sqlite.Open)

	// Stop between the first committed binding and the remaining inventory.
	h.id.Root = "idle"
	idle := inventory(h, "")
	require.Equal(t, store.AdoptionReady, idle.State)
	must(t, h.Store.AdoptImplementation(ctx, idle))
	owners := map[domain.SessionID]string{}
	lead := &leadReceiver{onInput: func() { t.Fatal("replayed initial turn") }}
	advance := func(id domain.SessionID) {
		h.id.Root = id
		rec, found, err := h.Store.GetSession(ctx, id)
		must(t, err)
		require.True(t, found)
		require.Equal(t, implementation, rec.WorkflowRef)
		require.Equal(t, "saved", rec.Metadata.Model)
		require.Equal(t, "/fixture/"+string(id), rec.Metadata.WorkspacePath)
		require.Equal(t, domain.ReviewerClaudeCode, rec.ReviewerHarness)
		require.False(t, rec.AutoReviewEnabled)
		host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec, StatusReadiness: "ready"}}, &reactionSink{}, &nativeLauncher{})
		host.Sessions = lead
		host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store})
		advanceLive(h, host)
		for _, step := range inspectStable(h).Steps {
			require.NotEqual(t, "task.lead", step.Name)
		}
		if run := owners[id]; run != "" {
			require.Equal(t, run, h.id.ID)
		}
		owners[id] = h.id.ID
	}
	for range 3 {
		h.restart()
		must(t, h.Store.ReconcileImplementationOwners(ctx, true))
		h.id = pinned
		require.Equal(t, view, h.view())
		for _, id := range []domain.SessionID{"idle", "active", "released"} {
			advance(id)
		}
		h.id.Root = "held"
		held := inventory(h, "")
		require.True(t, held.Held)
		require.Empty(t, held.Run)
		h.id.Root = "history"
		restoredHistory := inventory(h, "")
		require.Equal(t, store.AdoptionHistory, restoredHistory.State)
		require.Empty(t, restoredHistory.Run)
		h.id.Root = "uncertain"
		uncertain := inventory(h, "")
		require.Equal(t, store.AdoptionBlocked, uncertain.State)
		require.Contains(t, uncertain.Reason, "provider")
		require.Empty(t, uncertain.Run)
		for _, id := range []string{"approved", "active", "released"} {
			i, found, err := h.Store.GetWorkQueueItem(ctx, id)
			must(t, err)
			require.True(t, found)
			require.Equal(t, "lane", i.LaneID)
			require.False(t, i.Settings.AutoMerge)
			if id == "approved" {
				require.Equal(t, "pending", i.State)
				require.Empty(t, i.Settings.WorkflowRef)
				require.Contains(t, i.Error, "Review")
				continue
			}
			require.True(t, i.DispatchAccepted)
			require.Equal(t, implementation, i.Settings.WorkflowRef)
			require.Equal(t, "original-"+id, i.Attempt)
			if id == "released" {
				require.Equal(t, "completed", i.State)
				require.EqualValues(t, 2, i.PRCycle)
			} else {
				require.Equal(t, "running", i.Phase)
			}
			w, ok, err := h.Store.GetCoordinationWork(ctx, domain.WorkQueueLeadRequestID(id))
			must(t, err)
			require.True(t, ok)
			require.Equal(t, "turn-"+id, w.TargetTurnID)
			require.Equal(t, "accepted", w.WakeState)
		}
	}
	// A confirmed revocation releases the uncertain owner without another write.
	policy, err := h.Store.TaskAutoMerge(ctx, "uncertain")
	must(t, err)
	_, err = h.Store.SetTaskAutoMerge(ctx, "uncertain", false, policy.Revision)
	must(t, err)
	must(t, h.Store.ReconcileImplementationOwners(ctx, false))
	advance("uncertain")
	h.id.Root = "history"
	runLiveTaskCommand(t, h, domain.TaskRestore, "")
	must(t, h.Store.ReconcileImplementationOwners(ctx, true))
	restoredHistory := inventory(h, "")
	require.Equal(t, store.AdoptionHistory, restoredHistory.State)
	require.Empty(t, restoredHistory.Run)
	runLiveTaskCommand(t, h, domain.TaskReopen, "")
	resumeAdoption(t, h)
	must(t, h.Store.ReconcileImplementationOwners(ctx, false))
	advance("history")
	require.Equal(t, restoredHistory.Epoch+1, h.view().Epoch)
	require.Zero(t, lead.calls)
	must(t, h.Store.Close())

	// Restore a separate, stopped copy and inspect it before any adoption.
	restored := t.TempDir()
	must(t, os.CopyFS(restored, os.DirFS(backup)))
	for _, path := range []string{dir, restored} {
		db := openDB(path)
		var integrity string
		must(t, db.QueryRow("PRAGMA integrity_check").Scan(&integrity))
		require.Equal(t, "ok", integrity)
		count := func(query string, want int) {
			var n int
			must(t, db.QueryRow(query).Scan(&n))
			require.Equal(t, want, n, query)
		}
		count("SELECT count(*) FROM conversation_messages WHERE text='original brief'", 4)
		count("SELECT count(*) FROM conversation_turns", 4)
		count("SELECT count(*) FROM (SELECT root FROM workflow_runs WHERE active GROUP BY root HAVING count(*)>1)", 0)
		if path == restored {
			count("SELECT count(*) FROM workflow_runs", 1)
			count("SELECT count(*) FROM workflow_owners WHERE executor='legacy'", 6)
			count("SELECT count(*) FROM task_auto_merge WHERE enabled", 1)
			count("SELECT count(*) FROM task_workflows WHERE lifecycle='archived'", 1)
		} else {
			count("SELECT count(*) FROM task_auto_merge WHERE enabled", 0)
			count("SELECT count(*) FROM coordination_work_requests WHERE id LIKE 'queue-attention-active-%'", 0)
			count(`SELECT count(*) FROM coordination_work_requests WHERE id LIKE 'queue-retry-missing-pr-%'
				AND caller_session_id='active' AND target_session_id='active' AND wake_state='unavailable'`, 1)
			count("SELECT count(*) FROM workflow_owners WHERE executor='engine'", 7)
		}
		must(t, db.Close())
	}
}

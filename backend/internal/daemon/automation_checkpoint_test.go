package daemon

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Use the ordinary Codex launch, real signed transport, artifact registrar,
// scheduler and storage. Only the provider's turn is simulated.
func TestAutomationCheckpoint(t *testing.T) {
	for _, project := range []bool{false, true} {
		for _, memories := range []bool{false, true} {
			t.Run(fmt.Sprintf("project=%t/memories=%t", project, memories), func(t *testing.T) {
				testCheckpoint(t, project, memories)
			})
		}
	}
}

func testCheckpoint(t *testing.T, project, memories bool) {
	ctx := t.Context()
	root, mem := t.TempDir(), t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	input := scheduledTestInput(t, st, project)
	input.CheckpointName = "cursor.txt"
	input.UseMemories = memories
	const marker = "independent memory index"
	index := filepath.Join(mem, "MEMORY.md")
	require.NoError(t, os.WriteFile(index, []byte(marker), 0600))
	if memories {
		input.MemoryScope = "host"
	}
	if project {
		p, ok, err := st.GetProject(ctx, "p")
		require.NoError(t, err)
		require.True(t, ok)
		p.Config.MemoryDirectory = mem
		require.NoError(t, st.UpsertProject(ctx, p))
		if memories {
			input.MemoryScope = "project"
		}
	}
	now := time.Now().UTC().Truncate(time.Minute)
	host := startCheckpointFixture(t, ctx, root, mem, st, &now)
	defer func() { host.close() }()
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	base := "automations/" + string(a.ID)
	// Materialize two before the first finishes.
	now = a.NextRunAt.Add(time.Minute)
	var previous domain.SessionID
	var oldDir string
	var saved domain.CheckpointRef
	expected := ""
	cases := []string{"first", "replacement", "unchanged", "identical", "bad-write", "failed-turn", "retry", "reset", "fresh", "missing"}
	// Cover the full lifecycle once. Each combination verifies the queue,
	// replacement and restart with the selected memory source.
	if project || memories {
		cases = cases[:2]
	}
	for i, action := range cases {
		if i >= 2 {
			now = now.Add(time.Minute)
		}
		require.NoError(t, host.svc.Tick(ctx, now), action)
		if action == "missing" {
			page, err := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
			require.NoError(t, err)
			latest := page.Items[0]
			require.Equal(t, domain.AutomationRunFailed, latest.Status)
			require.Nil(t, latest.SessionID)
			require.Equal(t, "missing", latest.Checkpoint.Status)
			require.Empty(t, host.calls)
			break
		}
		var l checkpointLaunch
		select {
		case l = <-host.calls:
		case <-time.After(5 * time.Second):
			t.Fatal(action, "missing invocation")
		}
		c := l.cfg
		rec, err := host.sessions.GetRecord(ctx, c.SessionID)
		require.NoError(t, err)
		require.Equal(t, domain.HarnessCodex, rec.Harness)
		require.Equal(t, input.ApprovalMode, c.Permissions)
		require.Equal(t, memories, rec.UseMemories)
		require.Equal(t, memories, strings.Contains(c.SystemPrompt, marker))
		require.False(t, c.ReadOnly || c.DisableTools)
		require.NotEqual(t, previous, c.SessionID)
		require.Contains(t, l.brief, "ao artifact add cursor.txt")
		require.Contains(t, c.SystemPrompt, "`"+filepath.ToSlash(rec.Metadata.ArtifactDir)+"`")
		require.NotContains(t, l.brief, "report.txt")
		if oldDir != "" {
			require.NotContains(t, c.SystemPrompt+l.brief, filepath.ToSlash(oldDir)+"`")
		}
		oldDir, previous = rec.Metadata.ArtifactDir, c.SessionID
		dir := filepath.Join(c.WorkspacePath, ".ao-checkpoint")
		if expected == "" {
			require.NoDirExists(t, dir)
			require.NotContains(t, l.brief, `"readOnlyInput":`)
		} else {
			require.Contains(t, l.brief, ".ao-checkpoint/cursor.txt")
			files, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, files, 1)
			file := filepath.Join(dir, "cursor.txt")
			data, err := os.ReadFile(file)
			require.NoError(t, err)
			require.Equal(t, expected, string(data))
			info, err := os.Stat(file)
			require.NoError(t, err)
			require.Zero(t, info.Mode().Perm()&0222)
		}
		require.NoFileExists(t, filepath.Join(c.WorkspacePath, "private.txt"))
		require.NoFileExists(t, filepath.Join(oldDir, "report.txt"))
		require.NoError(t, os.WriteFile(filepath.Join(c.WorkspacePath, "private.txt"), []byte("private"), 0600))
		register := func(name, value string, status int) {
			t.Helper()
			registerCheckpointArtifact(t, ctx, c, oldDir, name, value, status)
		}
		register("report.txt", "never hand this off", 200)
		answer := "done"
		status := "saved"
		before, err := host.svc.Get(ctx, a.ID)
		require.NoError(t, err)
		generation := before.CheckpointGeneration
		switch action {
		case "unchanged":
			status = "unchanged"
		case "identical":
			register("cursor.txt", expected, 200)
			status = "unchanged"
		case "bad-write":
			register("cursor.txt", strings.Repeat("x", domain.MaxCheckpointBytes+1), 400)
			status = "failed"
		case "failed-turn":
			register("cursor.txt", "failed", 200)
			answer = ""
			status = "failed"
		case "reset":
			register("cursor.txt", "stale", 200)
			req := fmt.Sprintf(`{"requestId":"reset","expectedRevision":1,"expectedGeneration":%d}`, generation)
			scheduleRequest(t, host.router, "POST", base+"/reset-checkpoint", req, 200, nil)
			scheduleRequest(t, host.router, "POST", base+"/reset-checkpoint", req, 200, nil)
			expected, status = "", "superseded"
		default:
			expected = action
			register("cursor.txt", expected, 200)
			require.NoError(t, os.WriteFile(filepath.Join(oldDir, "cursor.txt"), []byte("later edit"), 0600))
		}
		host.answers <- answer
		waitTurn(t, st, c.SessionID)
		if action == "retry" {
			failCheckpointCommit(t, ctx, root, host.svc)
			failed, err := host.svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, err)
			require.Equal(t, "checkpoint-finalize", failed.Run.Stage)
			require.Equal(t, "failed", failed.Run.Checkpoint.Status)
			require.NoDirExists(t, c.WorkspacePath)
			req := fmt.Sprintf(`{"requestId":"finish","expectedRevision":1,"expectedAttempt":1,"expectedGeneration":%d}`, generation)
			for range 2 {
				scheduleRequest(t, host.router, "POST", base+"/runs/"+string(failed.Run.ID)+"/retry-finalization", req, 200, nil)
			}
			require.Empty(t, host.calls)
		}
		require.NoError(t, host.svc.Reconcile(ctx))
		require.NoDirExists(t, c.WorkspacePath)
		var detail controllers.AutomationRunDetailResponse
		scheduleRequest(t, host.router, "GET", base+"/runs/"+string(*rec.AutomationRunID), "", 200, &detail)
		require.NotNil(t, detail.Run.Checkpoint)
		m := detail.Run.Checkpoint
		require.Equal(t, status, m.Status, action)
		require.Len(t, detail.Turn.Artifacts, 1)
		require.Equal(t, "report.txt", detail.Turn.Artifacts[0].Path)
		if saved.ArtifactID != "" {
			require.Equal(t, []domain.CheckpointRef{saved}, m.Inputs)
		}
		if status == "saved" {
			require.Len(t, m.Outputs, 1)
			saved = m.Outputs[0]
			require.Equal(t, c.SessionID, saved.SessionID)
			require.NotEmpty(t, saved.ArtifactID)
			require.Positive(t, saved.Version)
		}
		if status == "superseded" {
			saved = domain.CheckpointRef{}
		}
		if action == "first" {
			require.NoError(t, host.sessions.manager.DeleteSession(ctx, c.SessionID, false))
			require.NoError(t, host.versions.DeleteSession(ctx, c.SessionID))
			host.close()
			st, err = sqlite.OpenPreMigrated(root)
			require.NoError(t, err)
			host = startCheckpointFixture(t, ctx, root, mem, st, &now)
		}
		var preview controllers.AutomationCheckpointPreviewResponse
		scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &preview)
		require.Equal(t, expected, preview.Text)
		if saved.ArtifactID != "" {
			require.Equal(t, []domain.CheckpointRef{saved}, preview.Checkpoint.Inputs)
		}
		if action == "fresh" {
			execCheckpointFault(t, ctx, root, "DELETE FROM automation_checkpoint_files WHERE run_id=?", saved.RunID)
			var missing controllers.AutomationCheckpointPreviewResponse
			scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &missing)
			require.Equal(t, "missing", missing.Checkpoint.Status)
			require.Empty(t, missing.Text)
			var definition controllers.AutomationEnvelope
			scheduleRequest(t, host.router, "GET", base, "", 200, &definition)
			require.Equal(t, "missing", definition.Automation.Checkpoint.Status)
			var page controllers.ListAutomationsResponse
			scheduleRequest(t, host.router, "GET", "automations", "", 200, &page)
			require.Len(t, page.Automations, 1)
			require.Equal(t, definition.Automation.Checkpoint, page.Automations[0].Checkpoint)
		}
	}
	if project && memories {
		// A new prompt in the same workspace needs consent to keep the file.
		edit := fmt.Sprintf(`{"requestId":"prompt","expectedRevision":%d,"prompt":"Summarize the changes"`, a.Revision)
		scheduleRequest(t, host.router, "PATCH", base, edit+`}`, 409, nil)
		var before, after controllers.AutomationCheckpointPreviewResponse
		scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &before)
		confirm := edit + fmt.Sprintf(`,"confirmCheckpointGeneration":%d}`, before.Checkpoint.Generation)
		for range 2 {
			scheduleRequest(t, host.router, "PATCH", base, confirm, 200, nil)
		}
		scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &after)
		require.NotEmpty(t, before.Text)
		require.Equal(t, before.Text, after.Text)
		require.Equal(t, before.Checkpoint.Inputs, after.Checkpoint.Inputs)
		require.Equal(t, before.Checkpoint.Generation+1, after.Checkpoint.Generation)
	}
	if project && !memories {
		now = now.Add(time.Minute)
		require.NoError(t, host.svc.Reconcile(ctx))
		page, err := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
		require.NoError(t, err)
		queued := page.Items[0]
		require.Equal(t, domain.AutomationRunPending, queued.Status)
		// Moving the schedule must not expose the project's last checkpoint
		// to a fresh standalone session. Keep the earlier run's receipt.
		move := fmt.Sprintf(`{"requestId":"move","expectedRevision":%d,"target":"standalone"`, a.Revision)
		scheduleRequest(t, host.router, "PATCH", base, move+`}`, 409, nil)
		scheduleRequest(t, host.router, "PATCH", base, move+`,"confirmCheckpointGeneration":0}`, 409, nil)
		var before controllers.AutomationCheckpointPreviewResponse
		scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &before)
		require.NotEmpty(t, before.Text)
		confirm := move + fmt.Sprintf(`,"confirmCheckpointGeneration":%d}`, before.Checkpoint.Generation)
		var moved controllers.AutomationEnvelope
		scheduleRequest(t, host.router, "PATCH", base, confirm, 200, &moved)
		require.Equal(t, before.Checkpoint.Generation+1, moved.Automation.CheckpointGeneration)
		var after controllers.AutomationCheckpointPreviewResponse
		scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &after)
		require.Equal(t, "empty", after.Checkpoint.Status)
		require.Empty(t, after.Text)
		var detail controllers.AutomationRunDetailResponse
		scheduleRequest(t, host.router, "GET", base+"/runs/"+string(saved.RunID), "", 200, &detail)
		require.Equal(t, "p", detail.Settings.ProjectID)
		require.Equal(t, []domain.CheckpointRef{saved}, detail.Run.Checkpoint.Outputs)

		require.NoError(t, host.svc.Tick(ctx, now))
		blocked, err := host.svc.Detail(ctx, a.ID, queued.ID)
		require.NoError(t, err)
		require.Equal(t, domain.AutomationRunFailed, blocked.Run.Status)
		require.Equal(t, "checkpoint-input", blocked.Run.Stage)
		require.Equal(t, "superseded", blocked.Run.Checkpoint.Status)
		require.Nil(t, blocked.Run.SessionID)
		require.Empty(t, host.calls)
	}
	data, err := os.ReadFile(index)
	require.NoError(t, err)
	require.Equal(t, marker, string(data))
}

type checkpointLaunch struct {
	cfg   ports.ChatStartConfig
	brief string
}

type checkpointRuntime struct {
	sessions *scheduledSessions
	versions *artifactversions.Capturer
	svc      *automation.Service
	router   http.Handler
	calls    chan checkpointLaunch
	answers  chan string
	close    func()
}

func startCheckpointFixture(t *testing.T, ctx context.Context, root, mem string, st *sqlite.Store, now *time.Time, configure ...func(*scheduledDriver)) checkpointRuntime {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	b, err := agentcli.New(root, st)
	require.NoError(t, err)

	calls := make(chan checkpointLaunch, 1)
	answers := make(chan string, 1)
	driver := scheduledDriver{broker: b, defaults: scheduledDefaults{mem}, generate: func(ctx context.Context, c ports.ChatStartConfig, prompt string) (string, error) {
		calls <- checkpointLaunch{c, prompt}
		select {
		case answer := <-answers:
			return answer, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}}
	for _, apply := range configure {
		apply(&driver)
	}
	sessions := standaloneSessions(st, root, driver)
	if driver.checkpoint && driver.Harness() == domain.HarnessCodex {
		sessions.manager.SetAgentAccounts(checkpointAccounts(t, st))
	}
	versions := artifactversions.New(st, root, slog.Default())
	sessions.Service = session.NewWithDeps(session.Deps{Manager: sessions.manager, Store: st, DataDir: root, ArtifactTracker: versions, ArtifactDeleter: versions})

	deps := automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return *now }}
	svc := automation.New(deps)
	router := chi.NewRouter()
	controller := &controllers.SessionsController{Svc: sessions.Service, DataDir: root}
	router.Use(caller.Middleware, controller.TaskAgentMutationGuard)
	router.Route("/api/v1", func(r chi.Router) {
		controller.Register(r)
		(&controllers.AutomationsController{Svc: svc}).Register(r)
	})
	done := make(chan struct{})
	go func() { defer close(done); _ = b.Serve(ctx, router) }()
	return checkpointRuntime{sessions, versions, svc, router, calls, answers, func() {
		cancel()
		<-done
		require.NoError(t, st.Close())
	}}
}

func registerCheckpointArtifact(t *testing.T, ctx context.Context, c ports.ChatStartConfig, oldDir, name, value string, status int) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(oldDir, name), []byte(value), 0600))
	tr, ok, err := agentcli.Client(func(k string) string { return c.Env[k] })
	require.NoError(t, err)
	require.True(t, ok)
	req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1/api/v1/sessions/"+c.Env["AO_SESSION_ID"]+"/artifact-registrations", strings.NewReader(`{"paths":["`+name+`"]}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := tr.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, status, resp.StatusCode, string(body))
}

// The turn can be terminal while the session still has a write in progress.
// Match the store's busy timeout on the separate fault-injection connection.
func execCheckpointFault(t *testing.T, ctx context.Context, root, query string, args ...any) {
	t.Helper()
	file := url.URL{Path: filepath.Join(root, "ao.db")}
	db, err := sql.Open("sqlite", "file:"+file.EscapedPath()+"?mode=rw&_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(ctx, query, args...)
	require.NoError(t, err)
}

func failCheckpointCommit(t *testing.T, ctx context.Context, root string, svc *automation.Service) {
	t.Helper()
	execCheckpointFault(t, ctx, root, `CREATE TRIGGER fail_checkpoint BEFORE UPDATE OF checkpoint_generation ON automations BEGIN SELECT RAISE(ABORT,'simulated write failure'); END;`)
	require.ErrorContains(t, svc.Reconcile(ctx), "simulated write failure")
	execCheckpointFault(t, ctx, root, "DROP TRIGGER fail_checkpoint")
}

// Stop between provider completion and scheduler reconciliation. The signed
// session is still live, but the assigned turn can no longer register state.
func TestAutomationCheckpointAfterTurn(t *testing.T) {
	host := completedCheckpointTurn(t, false)
	ctx := t.Context()
	rec, err := host.sessions.GetRecord(ctx, host.config.SessionID)
	require.NoError(t, err)
	require.False(t, rec.IsTerminated)
	require.Empty(t, host.run.TurnResult)
	registerCheckpointArtifact(t, ctx, host.config, rec.Metadata.ArtifactDir, "cursor.txt", "late", 409)
	require.NoError(t, host.svc.Reconcile(ctx))
	after, ok, err := host.store.GetAutomationRun(ctx, host.run.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Empty(t, after.Checkpoint.Outputs)
	require.Equal(t, "checkpoint-output", after.Stage)
	current, err := host.svc.Get(ctx, host.run.AutomationID)
	require.NoError(t, err)
	require.Zero(t, current.CheckpointGeneration)
	require.Empty(t, current.CheckpointHead.Inputs)
}

func TestAutomationCheckpointRetryConflict(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		chained, held, intermediate bool
	}{
		{name: "direct"},
		{name: "held", held: true},
		{name: "chained", chained: true},
		{name: "chained-held", chained: true, held: true},
		{name: "finalized-intermediate", chained: true, intermediate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := completedCheckpointTurn(t, true)
			ctx := t.Context()
			failCheckpointCommit(t, ctx, host.root, host.svc)
			base := "automations/" + string(host.run.AutomationID)
			trigger := host.run.ID
			if tc.intermediate {
				// Finalize a retry while its original trigger stays failed.
				scheduleRequest(t, host.router, "POST", base+"/runs/"+string(trigger)+"/retry", `{"requestId":"first-retry","expectedRevision":1,"expectedAttempt":1}`, 200, nil)
				host.completeTurn(t, host.run.ScheduledFor, true)
				require.Equal(t, trigger, host.run.RetryOf)
				failCheckpointCommit(t, ctx, host.root, host.svc)
			}
			route := base + "/runs/" + string(host.run.ID)
			var queued controllers.AutomationControlResponse
			scheduleRequest(t, host.router, "POST", route+"/retry", `{"requestId":"rerun","expectedRevision":1,"expectedAttempt":1}`, 200, &queued)
			parent := host.run.ID
			if tc.chained {
				require.Equal(t, string(parent), queued.Run.RetryOf)
				parent = domain.AutomationRunID(queued.Run.ID)
				retryRoute := base + "/runs/" + queued.Run.ID
				var stopped controllers.AutomationControlResponse
				scheduleRequest(t, host.router, "POST", retryRoute+"/stop", `{"requestId":"stop","expectedRevision":1,"expectedAttempt":0}`, 200, &stopped)
				require.Equal(t, "cancelled", stopped.Run.Status)
				scheduleRequest(t, host.router, "POST", retryRoute+"/retry", `{"requestId":"again","expectedRevision":1,"expectedAttempt":0}`, 200, &queued)
			}
			revision := 1
			if tc.held {
				scheduleRequest(t, host.router, "POST", base+"/archive", `{"requestId":"archive","expectedRevision":1}`, 200, nil)
				scheduleRequest(t, host.router, "POST", base+"/restore", `{"requestId":"restore","expectedRevision":2}`, 200, nil)
				revision = 3
			}
			pending, found, err := host.store.GetAutomationRun(ctx, domain.AutomationRunID(queued.Run.ID))
			require.NoError(t, err)
			require.True(t, found)
			require.Equal(t, tc.held, pending.Held)
			require.Equal(t, domain.AutomationRunPending, pending.Status)
			require.Equal(t, parent, pending.RetryOf)
			require.NotNil(t, pending.RetryContext)
			require.Equal(t, trigger, pending.RetryContext.OriginalRunID)
			body := fmt.Sprintf(`{"requestId":"finish","expectedRevision":%d,"expectedAttempt":1,"expectedGeneration":0}`, revision)
			scheduleRequest(t, host.router, "POST", route+"/retry-finalization", body, 409, nil)
			original, err := host.svc.Detail(ctx, host.run.AutomationID, host.run.ID)
			require.NoError(t, err)
			require.Equal(t, domain.AutomationRunFailed, original.Run.Status)
			require.Equal(t, "checkpoint-finalize", original.Run.Stage)
			current, err := host.svc.Get(ctx, host.run.AutomationID)
			require.NoError(t, err)
			require.Zero(t, current.CheckpointGeneration)
			require.Empty(t, current.CheckpointHead.Inputs)

			// Once the last retry is cancelled, an unrelated pending run
			// must not prevent finalizing the original checkpoint.
			if tc.held {
				return
			}
			scheduleRequest(t, host.router, "POST", base+"/runs/"+queued.Run.ID+"/stop", `{"requestId":"stop-last","expectedRevision":1,"expectedAttempt":0}`, 200, nil)
			scheduleRequest(t, host.router, "POST", base+"/run-now", `{"requestId":"manual","expectedRevision":1}`, 200, nil)
			scheduleRequest(t, host.router, "POST", route+"/retry-finalization", body, 200, nil)
			current, err = host.svc.Get(ctx, host.run.AutomationID)
			require.NoError(t, err)
			require.EqualValues(t, 1, current.CheckpointGeneration)
			require.Equal(t, host.run.Checkpoint.Outputs, current.CheckpointHead.Inputs)

			// A delayed retry of the cancelled descendant must not replay
			// the trigger after finalization wins the transaction.
			filter := domain.AutomationRunFilter{AutomationID: host.run.AutomationID}
			before, err := host.svc.Runs(ctx, filter)
			require.NoError(t, err)
			scheduleRequest(t, host.router, "POST", base+"/runs/"+queued.Run.ID+"/retry", `{"requestId":"delayed","expectedRevision":1,"expectedAttempt":0}`, 409, nil)
			after, err := host.svc.Runs(ctx, filter)
			require.NoError(t, err)
			require.Equal(t, before.Total, after.Total)
			require.Empty(t, host.calls)
		})
	}
}

func TestAutomationCheckpointReadFailure(t *testing.T) {
	host := completedCheckpointTurn(t, true)
	ctx := t.Context()
	require.NoError(t, host.svc.Reconcile(ctx))
	base := "automations/" + string(host.run.AutomationID)
	var queued controllers.AutomationControlResponse
	scheduleRequest(t, host.router, "POST", base+"/run-now", `{"requestId":"next","expectedRevision":1}`, 200, &queued)
	// Make only the pin lookup fail while leaving the selected row intact.
	execCheckpointFault(t, ctx, host.root, "ALTER TABLE automation_checkpoint_files RENAME TO temporarily_unavailable")
	for _, path := range []string{base + "/checkpoint/cursor.txt", base, "automations"} {
		t.Run(path, func(t *testing.T) {
			body := scheduleRequest(t, host.router, "GET", path, "", 500, nil)
			require.Contains(t, body, "CHECKPOINT_READ_FAILED")
			require.NotContains(t, body, "no such table")
		})
	}
	now := host.run.ScheduledFor
	_, claimed, err := host.store.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.Error(t, err)
	require.False(t, claimed)
	pending, ok, err := host.store.GetAutomationRun(ctx, domain.AutomationRunID(queued.Run.ID))
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, domain.AutomationRunPending, pending.Status)
	require.Zero(t, pending.AttemptCount)
	require.Nil(t, pending.Checkpoint)
	execCheckpointFault(t, ctx, host.root, "ALTER TABLE temporarily_unavailable RENAME TO automation_checkpoint_files")
	next, claimed, err := host.store.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, claimed)
	require.Equal(t, pending.ID, next.ID)
	require.Equal(t, "ready", next.Checkpoint.Status)
	require.Equal(t, host.run.Checkpoint.Outputs, next.Checkpoint.Inputs)
	ref := next.Checkpoint.Inputs[0]
	ref.Version++
	_, err = host.store.ReadCheckpoint(ctx, next.AutomationID, ref)
	require.ErrorIs(t, err, domain.ErrCheckpointMissing)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = host.store.ReadCheckpoint(cancelled, next.AutomationID, next.Checkpoint.Inputs[0])
	require.ErrorIs(t, err, context.Canceled)
}

type checkpointTurn struct {
	checkpointRuntime
	store  *sqlite.Store
	root   string
	run    domain.AutomationRun
	config ports.ChatStartConfig
}

func completedCheckpointTurn(t *testing.T, save bool) checkpointTurn {
	t.Helper()
	ctx := t.Context()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Minute)
	host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now)
	t.Cleanup(host.close)
	input := standaloneInput()
	input.CheckpointName = "cursor.txt"
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	now = a.NextRunAt
	turn := checkpointTurn{checkpointRuntime: host, store: st, root: root}
	turn.completeTurn(t, now, save)
	return turn
}

func (host *checkpointTurn) completeTurn(t *testing.T, now time.Time, save bool) {
	t.Helper()
	ctx := t.Context()
	require.NoError(t, host.svc.Tick(ctx, now))
	var launch checkpointLaunch
	select {
	case launch = <-host.calls:
	case <-time.After(5 * time.Second):
		t.Fatal("missing invocation")
	}
	rec, err := host.sessions.GetRecord(ctx, launch.cfg.SessionID)
	require.NoError(t, err)
	if save {
		registerCheckpointArtifact(t, ctx, launch.cfg, rec.Metadata.ArtifactDir, "cursor.txt", "state", 200)
	}
	host.answers <- "done"
	waitTurn(t, host.store, rec.ID)
	run, ok, err := host.store.GetAutomationRun(ctx, *rec.AutomationRunID)
	require.NoError(t, err)
	require.True(t, ok)
	host.run, host.config = run, launch.cfg
}

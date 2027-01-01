package daemon

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"net/http"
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
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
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
		case <-ctx.Done():
			t.Fatal(action, ctx.Err())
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
		require.Contains(t, c.SystemPrompt, rec.Metadata.ArtifactDir)
		require.NotContains(t, l.brief, "report.txt")
		if oldDir != "" {
			require.NotContains(t, c.SystemPrompt+l.brief, oldDir+"`")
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
			db, err := sql.Open("sqlite", filepath.Join(root, "ao.db"))
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, `CREATE TRIGGER fail_checkpoint BEFORE UPDATE OF checkpoint_generation ON automations BEGIN SELECT RAISE(ABORT,'simulated write failure'); END;`)
			require.NoError(t, err)
			require.ErrorContains(t, host.svc.Reconcile(ctx), "simulated write failure")
			_, err = db.ExecContext(ctx, "DROP TRIGGER fail_checkpoint")
			require.NoError(t, err)
			require.NoError(t, db.Close())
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
			db, err := sql.Open("sqlite", filepath.Join(root, "ao.db"))
			require.NoError(t, err)
			_, err = db.ExecContext(ctx, "DELETE FROM automation_checkpoint_files WHERE run_id=?", saved.RunID)
			require.NoError(t, err)
			require.NoError(t, db.Close())
			var missing controllers.AutomationCheckpointPreviewResponse
			scheduleRequest(t, host.router, "GET", base+"/checkpoint/cursor.txt", "", 200, &missing)
			require.Equal(t, "missing", missing.Checkpoint.Status)
			require.Empty(t, missing.Text)
		}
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

func startCheckpointFixture(t *testing.T, ctx context.Context, root, mem string, st *sqlite.Store, now *time.Time) checkpointRuntime {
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
	sessions := standaloneSessions(st, root, driver)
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

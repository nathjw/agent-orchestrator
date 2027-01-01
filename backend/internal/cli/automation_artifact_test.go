package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/sessionartifacts"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationSignedArtifactCommands(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := t.TempDir()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	a, err := st.CreateAutomation(ctx, domain.Automation{
		ID: "schedule", CheckpointName: "cursor.txt", Target: domain.AutomationStandalone, Harness: domain.HarnessCodex, Kind: domain.KindWorker, Enabled: true,
		DisplayName: "test", Prompt: "test", RRuleText: "FREQ=DAILY", Timezone: "UTC", NextRunAt: now, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	_, _, err = st.CreateAutomationRun(ctx, domain.AutomationRun{ID: "run", AutomationID: a.ID, ScheduledFor: now, Status: domain.AutomationRunPending, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	run, claimed, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, claimed)
	rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{
		AutomationRunID: &run.ID, AutomationInvocation: true, Mode: domain.SessionModeChat, Kind: domain.KindWorker, Harness: a.Harness,
		TaskType: domain.TaskPlanning, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	dir := sessionartifacts.Dir(root, rec.ID)
	require.NoError(t, os.MkdirAll(dir, 0700))
	_, err = st.UpdateSessionArtifactOutput(ctx, rec.ID, dir, rec.OutputType)
	require.NoError(t, err)
	conv, err := st.CreateConversation(ctx, "conversation", domain.ConversationScopeSession, rec.ProjectID, rec.ID, now)
	require.NoError(t, err)
	require.NoError(t, st.AdoptProviderTurn(ctx, conv.ID, rec.ID, "generation", "turn", "provider", now))
	require.NoError(t, st.BindAutomationTurn(ctx, run.ID, rec.ID, "turn"))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "report.txt"), []byte("saved result"), 0600))
	svc := session.NewWithDeps(session.Deps{Store: st, DataDir: root, ArtifactTracker: artifactversions.New(st, root, nil)})
	router := chi.NewRouter()
	sessions := &controllers.SessionsController{Svc: svc, DataDir: root}
	router.Use(caller.Middleware, sessions.TaskAgentMutationGuard)
	router.Route("/api/v1", sessions.Register)
	broker, err := agentcli.New(root, st)
	require.NoError(t, err)
	done := make(chan struct{})
	go func() { defer close(done); _ = broker.Serve(ctx, router) }()
	defer func() { cancel(); <-done }()
	env, err := broker.Env(ctx, agentcli.Principal{SessionID: string(rec.ID)})
	require.NoError(t, err)
	cfg := setConfigEnv(t)
	require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: now}))
	t.Setenv("AO_SESSION_ID", string(rec.ID))
	t.Setenv("AO_PROJECT_ID", "")
	for key, value := range env {
		t.Setenv(key, value)
	}
	t.Run("add", func(t *testing.T) {
		out, stderr, err := executeCLI(t, Deps{}, "artifact", "add", "report.txt")
		require.NoError(t, err, stderr)
		require.Contains(t, out, "report.txt")
		rows, err := st.ListSessionArtifacts(ctx, rec.ID)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.Equal(t, "report.txt", rows[0].Path)
		require.NotNil(t, rows[0].RegisteredAt)
		_, _, err = executeCLI(t, Deps{}, "artifact", "add", "report.txt", "--show")
		require.ErrorContains(t, err, "AGENT_CLI_SCOPE")
	})
	t.Run("checkpoint", func(t *testing.T) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "cursor.txt"), []byte("next"), 0600))
		_, err := svc.RegisterArtifacts(ctx, rec.ID, []string{"cursor.txt"})
		require.Error(t, err, "unbound registration must not set state")
		out, stderr, err := executeCLI(t, Deps{}, "artifact", "add", "cursor.txt")
		require.NoError(t, err, stderr)
		require.Contains(t, out, "cursor.txt")
		updated, _, err := st.GetAutomationRun(ctx, run.ID)
		require.NoError(t, err)
		require.Len(t, updated.Checkpoint.Outputs, 1)
		ref := updated.Checkpoint.Outputs[0]
		require.Equal(t, "cursor.txt", ref.Name)
		require.True(t, ref.Matches([]byte("next")))
		_, err = st.ReadCheckpoint(ctx, "other", ref)
		require.Error(t, err)
	})
	const spaced = "daily résumé.txt"
	require.NoError(t, os.WriteFile(filepath.Join(dir, spaced), []byte("daily result"), 0600))
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "report.txt"},
		{[]string{"read", "report.txt"}, "saved result"},
		{[]string{"read", spaced}, "daily result"},
	} {
		t.Run(tc.args[len(tc.args)-1], func(t *testing.T) {
			out, stderr, err := executeCLI(t, Deps{}, append([]string{"artifact"}, tc.args...)...)
			require.NoError(t, err, stderr)
			require.Contains(t, out, tc.want)
			_, _, err = executeCLI(t, Deps{}, append(append([]string{"artifact"}, tc.args...), "--session", "other")...)
			require.Error(t, err)
		})
	}
	require.NoError(t, st.CaptureAutomationTurn(ctx, domain.AutomationTurn{ID: run.ID, SessionID: rec.ID, StartedAt: now, FinishedAt: time.Now(), Outcome: "completed"}))
	saved, found, err := st.GetAutomationRun(ctx, run.ID)
	require.NoError(t, err)
	require.True(t, found)
	var turn domain.AutomationTurn
	require.NoError(t, json.Unmarshal([]byte(saved.TurnResult), &turn))
	require.Len(t, turn.Artifacts, 1)
	require.Equal(t, "report.txt", turn.Artifacts[0].Path)
	signed := caller.WithAutomationIdentity(ctx, string(rec.ID), "", rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(run.ID))
	_, err = svc.Get(signed, "other")
	require.ErrorContains(t, err, "outside the scheduled session")
	forged := caller.WithAutomationIdentity(ctx, string(rec.ID), "", rec.CreatedAt.UTC().Format(time.RFC3339Nano), "stale")
	_, err = svc.Get(forged, rec.ID)
	require.ErrorContains(t, err, "outside the scheduled session")
}

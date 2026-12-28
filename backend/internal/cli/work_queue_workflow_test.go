package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestWorkQueueWorkflowThroughScopedCLI(t *testing.T) {
	cfg := setConfigEnv(t)
	dir, err := os.MkdirTemp("", "ao-queue-")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("AO_DATA_DIR", dir)
	now := time.Now()
	require.NoError(t, runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: now}))
	db := sqlitetest.MustOpenAt(t, dir)
	ctx, cancel := context.WithCancel(t.Context())
	defaults := domain.WorkQueueSettings{TaskType: domain.TaskImplementation, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat}
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	actor, err := db.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeChat, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	t.Setenv("AO_SESSION_ID", string(actor.ID))
	t.Setenv("AO_PROJECT_ID", "p")
	queue := workqueue.New(workqueue.Deps{Store: db, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return defaults, nil }})
	router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{WorkQueue: queue}, httpd.ControlDeps{})
	broker, err := agentcli.New(dir, db)
	require.NoError(t, err)
	t.Cleanup(func() { _ = broker.Close() })
	env, err := broker.Env(ctx, agentcli.Principal{SessionID: string(actor.ID), ProjectID: "p"})
	require.NoError(t, err)
	for k, v := range env {
		t.Setenv(k, v)
	}
	done := make(chan error, 1)
	go func() { done <- broker.Serve(ctx, router) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(5 * time.Second):
			t.Error("broker did not shut down")
		}
	})

	run := func(args ...string) workqueue.AgentDraftEditResult {
		t.Helper()
		out, _, err := executeCLI(t, Deps{}, append([]string{"work-queue"}, args...)...)
		require.NoError(t, err)
		var result workqueue.AgentDraftEditResult
		require.NoError(t, json.Unmarshal([]byte(out), &result))
		return result
	}
	raised := run("raise", "--request-id", "trial", "--title", "Trial", "--description", "Try this", "--workflow", domain.ImplementationWorkflow).Item
	require.True(t, raised.Draft)
	require.Equal(t, domain.ImplementationWorkflow, raised.Settings.WorkflowRef)
	require.NotEmpty(t, raised.Settings.WorkflowSnapshot)
	require.Equal(t, raised, run("read", raised.ID).Item)
	plain := run("raise", "--request-id", "ordinary", "--title", "Ordinary", "--description", "Use defaults").Item
	require.True(t, plain.Draft)
	require.Empty(t, plain.Settings.WorkflowRef)
	require.Empty(t, plain.Settings.WorkflowSnapshot)
	edit := run("edit", plain.ID, "--revision", strconv.FormatInt(plain.Revision, 10), "--workflow", domain.ImplementationWorkflow)
	require.Equal(t, []string{"workflowRef"}, edit.ChangedFields)
	require.Equal(t, raised.Settings, edit.Item.Settings)
	out, _, err := executeCLI(t, Deps{}, "work-queue", "list")
	require.NoError(t, err)
	var view domain.WorkQueueView
	require.NoError(t, json.Unmarshal([]byte(out), &view))
	require.Len(t, view.Items, 2)
	for _, item := range view.Items {
		require.True(t, item.Draft)
		require.Empty(t, item.LeadSessionID)
		require.Equal(t, domain.ImplementationWorkflow, item.WorkflowRef)
	}
	cleared := run("edit", plain.ID, "--revision", strconv.FormatInt(edit.Item.Revision, 10), "--clear-workflow")
	require.Equal(t, []string{"workflowRef"}, cleared.ChangedFields)
	require.Equal(t, plain.Settings, cleared.Item.Settings)

	pending := run("mark-pending", raised.ID, "--revision", strconv.FormatInt(raised.Revision, 10))
	require.Equal(t, []string{"draft"}, pending.ChangedFields)
	require.False(t, pending.Item.Draft)
	require.Equal(t, "pending", pending.Item.State)
	require.Equal(t, raised.Revision+1, pending.Item.Revision)
	require.Equal(t, raised.Settings, pending.Item.Settings)
	require.Equal(t, pending.Item, run("read", raised.ID).Item)
	_, _, err = executeCLI(t, Deps{}, "work-queue", "return-to-draft", raised.ID, "--revision", strconv.FormatInt(raised.Revision, 10))
	require.Equal(t, 1, ExitCode(err))
	require.ErrorContains(t, err, "WORK_QUEUE_CHANGED")
	draft := run("return-to-draft", raised.ID, "--revision", strconv.FormatInt(pending.Item.Revision, 10)).Item
	require.True(t, draft.Draft)
	require.Equal(t, pending.Item.Revision+1, draft.Revision)
	revised := run("edit", raised.ID, "--revision", strconv.FormatInt(draft.Revision, 10), "--description", "Revised").Item
	require.True(t, revised.Draft)
	ready := run("mark-pending", raised.ID, "--revision", strconv.FormatInt(revised.Revision, 10)).Item
	require.False(t, ready.Draft)
	require.Equal(t, "Revised", ready.Prompt)
	require.Equal(t, raised.RaisedByAgent, ready.RaisedByAgent)
	require.Equal(t, ready, run("read", raised.ID).Item)
}

func TestWorkQueueWorkflowUsage(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "agent")
	t.Setenv("AO_PROJECT_ID", "p")
	t.Setenv("AO_SHELL_TERMINAL", "")
	for _, base := range [][]string{{"work-queue", "raise", "--request-id", "trial", "--title", "Trial", "--description", "Brief"}, {"work-queue", "edit", "item", "--revision", "1"}} {
		for _, flags := range [][]string{{"--workflow", ""}, {"--workflow", "missing-version"}, {"--workflow", "team.build@0"}, {"--workflow", "team.build@1", "--workflow", "team.build@2"}, {"--workflow", "team.build@1", "--clear-workflow"}} {
			_, _, err := executeCLI(t, Deps{}, append(base, flags...)...)
			require.Equal(t, 2, ExitCode(err), flags)
		}
	}
}

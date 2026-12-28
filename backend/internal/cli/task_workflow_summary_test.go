package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

type stoppedLead struct{}

func (stoppedLead) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (stoppedLead) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

func TestTaskWorkflowSummaryRoundTrip(t *testing.T) {
	cfg := setConfigEnv(t)
	ctx, now := t.Context(), time.Now()
	st := sqlitetest.MustOpen(t)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: now}))
	ref, launch, err := st.ResolveRootWorkflow(ctx, "demo", domain.KindWorker, "", flow.Selection{Harness: "codex"})
	require.NoError(t, err)
	root, err := st.CreateSession(ctx, domain.SessionRecord{Kind: domain.KindWorker, ProjectID: "demo", Harness: domain.HarnessCodex, WorkflowRef: ref, WorkflowLaunch: launch, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	require.NoError(t, st.ProvisionWorkflow(ctx, root.ID, "test", false))
	sessions := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st})
	server := httptest.NewServer(httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: sessions}, httpd.ControlDeps{}))
	defer server.Close()
	writeRunFileFor(t, cfg, server)
	read := func(lifecycle domain.TaskLifecycle, run, reason, detail string) domain.TaskWorkflow {
		t.Helper()
		response, err := http.Get(server.URL + "/api/v1/sessions/" + string(root.ID) + "/workflow")
		require.NoError(t, err)
		defer response.Body.Close()
		require.Equal(t, 200, response.StatusCode)
		body, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "session", "workflow", string(root.ID))
		require.NoError(t, err)
		require.JSONEq(t, string(body), out)
		var result struct{ Task domain.TaskWorkflow }
		require.NoError(t, json.Unmarshal(body, &result))
		task := result.Task
		require.Equal(t, root.ID, task.TaskID)
		require.Equal(t, lifecycle, task.Lifecycle)
		require.Equal(t, run, task.WorkflowRun)
		t.Logf("%s %q: %s | %s", task.Lifecycle, run, task.WaitReason, task.NextAction)
		if task.WaitReason != reason || task.NextAction != detail {
			t.Errorf("want %q and %q", reason, detail)
		}
		return task
	}
	change := func(task domain.TaskWorkflow, cmd domain.TaskCommand, request string) {
		t.Helper()
		_, err := taskworkflow.New(st, stoppedLead{}).Run(ctx, taskworkflow.Request{TaskID: root.ID, ExpectedRevision: task.Revision, RequestID: request, Command: cmd})
		require.NoError(t, err)
	}
	change(read(domain.TaskOpen, "", "Preparing lead", ""), domain.TaskHold, "first")
	change(read(domain.TaskOnHold, "", "Task on hold", "The workflow hasn’t started."), domain.TaskReleaseHold, "release")
	task := read(domain.TaskOpen, "", "Preparing lead", "")
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	require.NoError(t, err)
	co := svc.Coordinator{Store: st}
	run := svc.Run{Root: root.ID, ID: "current"}
	require.NoError(t, co.Start(ctx, svc.Launch{Run: run, Live: true, Epoch: task.Epoch, Plan: plan, Policy: 1, Inputs: plan.TaskInputs("test", nil), Context: flow.Record{"assign": false}}))
	view, err := co.View(ctx, run)
	require.NoError(t, err)
	review := flow.Evidence("ao.reviewBatch", flow.Check{State: flow.Blocked, Reason: "disabled"}, "review", flow.Subject{Scope: "review", Version: 1, Identity: "off"})
	require.NoError(t, co.Observe(ctx, run, view.Version, svc.Observation{Source: "review", Subjects: review.Subjects, Facts: []flow.Fact{review}}))
	change(read(domain.TaskOpen, run.ID, "Task open", "No pull request has been recorded."), domain.TaskHold, "second")
	read(domain.TaskOnHold, run.ID, "Task on hold", "The workflow is paused.")
}

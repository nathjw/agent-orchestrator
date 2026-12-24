package controllers_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func TestWorkflowRunReadContract(t *testing.T) {
	ctx := t.Context()
	db, err := sqlite.Open(t.TempDir())
	require.NoError(t, err)
	defer db.Close()
	now := time.Unix(1700000000, 0).UTC()
	require.NoError(t, db.UpsertProject(ctx, domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: now}))
	const ref = domain.ImplementationWorkflow
	launch, err := flow.ResolveImplementation(ref, "codex", "test", "default", "auto", false, false)
	require.NoError(t, err)
	plan, err := flow.Recompile(launch.Graph, launch.Snapshot)
	require.NoError(t, err)
	root, err := db.CreateSession(ctx, domain.SessionRecord{
		WorkflowRef: ref, WorkflowLaunch: launch, ProjectID: "demo", Kind: domain.KindWorker, Harness: domain.HarnessCodex,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	require.NoError(t, db.ProvisionWorkflow(ctx, root.ID, "private brief", true))
	c := &svc.Coordinator{Store: db, Clock: func() time.Time { return now }}
	id := svc.Run{Root: root.ID, ID: "fixture-run"}
	require.NoError(t, c.Start(ctx, svc.Launch{
		Live: true, Run: id, Epoch: 1, Policy: 1, Plan: plan,
		Inputs: flow.Record{"prompt": "private brief", "files": []any{}}, Context: flow.Record{"assign": true},
	}))
	router := chi.NewRouter()
	(&controllers.SessionsController{Workflows: c}).Register(router)
	get := func(ctx context.Context, query string, status int) []byte {
		t.Helper()
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequestWithContext(ctx, "GET", "/sessions/"+string(root.ID)+"/workflow/run"+query, nil))
		require.Equal(t, status, rr.Code, rr.Body.String())
		return rr.Body.Bytes()
	}
	before, err := c.View(ctx, id)
	require.NoError(t, err)
	raw := get(ctx, "", 200)
	require.NotContains(t, string(raw), "private brief")
	require.NotContains(t, string(raw), "Carry out")
	require.Equal(t, raw, get(ctx, "", 200))
	require.Equal(t, raw, get(ctx, "?knownSnapshot=other", 200))
	var full, delta svc.Inspection
	require.NoError(t, json.Unmarshal(raw, &full))
	require.NotNil(t, full.Topology)
	require.NoError(t, json.Unmarshal(get(ctx, "?knownSnapshot="+full.Snapshot, 200), &delta))
	require.Nil(t, delta.Topology)
	delta.Topology = full.Topology
	require.Equal(t, full, delta)
	get(ctx, "?beforeRevision=invalid", 400)
	get(ctx, "?beforeRevision=0", 400)
	var page svc.Inspection
	require.NoError(t, json.Unmarshal(get(ctx, "?beforeRevision=2&knownSnapshot="+full.Snapshot, 200), &page))
	require.Nil(t, page.Topology)
	require.Equal(t, full.Events, page.Events)
	require.Equal(t, full.Steps, page.Steps)
	require.NotContains(t, string(get(caller.WithAgentScope(ctx, "agent", "demo"), "", 403)), id.ID)
	after, err := c.View(ctx, id)
	require.NoError(t, err)
	require.Equal(t, before, after)
	// Keep the renderer example tied to a real HTTP response.
	const example = "../../../../frontend/src/renderer/components/testdata/implementation-run.json"
	expected, err := os.ReadFile(example)
	require.NoError(t, err)
	require.JSONEq(t, string(expected), string(raw))
}

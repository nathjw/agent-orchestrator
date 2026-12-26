package httpd

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	svc "github.com/aoagents/agent-orchestrator/backend/internal/service/workflow"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

// The first command waits for a human. No worker, SCM or host loop runs.
func androidRun(t *testing.T, st *sqlite.Store) *svc.Coordinator {
	t.Helper()
	ctx := t.Context()
	const ref = "lab.routes@1"
	src := strings.Replace(flow.Implementation, domain.ImplementationWorkflow, ref, 1)
	src = strings.Replace(src, "  - if: $ctx.assign", `  - id: check
    human: Which track?
    with: {brief: $in.prompt}
    choices: [north, south]
  - if: $ctx.assign`, 1)
	_, err := st.EditWorkflow(ctx, "lab", "publish", "", flow.Definition{Ref: ref, Source: src})
	require.NoError(t, err)
	l, err := st.ResolveWorkflow(ctx, "lab", flow.Selection{Ref: ref, Harness: "codex", Model: "test", Effort: "default", Permissions: "auto"})
	require.NoError(t, err)
	now := time.Now().UTC()
	rec, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "lab", Kind: domain.KindWorker,
		Harness: domain.HarnessCodex, WorkflowRef: ref, WorkflowLaunch: l, CreatedAt: now, UpdatedAt: now,
		Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: now}})
	require.NoError(t, err)
	require.Equal(t, domain.SessionID("lab-1"), rec.ID)
	require.NoError(t, st.ProvisionWorkflow(ctx, rec.ID, "survey", true))
	plan, err := flow.PinnedImplementation(l.Graph, l.Snapshot, ref, false, false)
	require.NoError(t, err)
	c := &svc.Coordinator{Store: st}
	require.NoError(t, c.Start(ctx, svc.Launch{Run: svc.Run{Root: rec.ID, ID: "routes"}, Live: true, Epoch: 1, Policy: 1,
		Plan: plan, Inputs: flow.Record{"prompt": "survey", "files": []any{}}, Context: flow.Record{"assign": true}}))
	return c
}

func TestAndroidWorkflowDecisionRace(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	_, st := androidQueue(t)
	router := NewRouterWithControl(config.Config{}, discardLogger(), nil, APIDeps{HostID: "lab", Workflows: androidRun(t, st)}, ControlDeps{})
	lan := NewMobileLAN(router, "lab", 0, discardLogger())
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	require.NoError(t, err)
	lan.UseDeviceCredentials(devices, nil)
	client := func(name string) func(*svc.GateInput) *httptest.ResponseRecorder {
		_, token, err := devices.Issue(name, name, time.Now())
		require.NoError(t, err)
		return func(in *svc.GateInput) *httptest.ResponseRecorder {
			method, payload := "GET", ""
			if in != nil {
				b, _ := json.Marshal(in)
				method, payload = "POST", string(b)
			}
			req := httptest.NewRequest(method, "/api/v1/sessions/lab-1/workflow/run", strings.NewReader(payload))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-AO-Expected-Host-ID", "lab")
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			lan.handler.ServeHTTP(res, req)
			return res
		}
	}
	phone, desktop := client("android"), client("windows")
	read := func() svc.StepView {
		res := phone(nil)
		require.Equal(t, 200, res.Code)
		var run svc.Inspection
		require.NoError(t, json.Unmarshal(res.Body.Bytes(), &run))
		return run.Steps[0]
	}
	gate := read()
	require.Equal(t, "decide", gate.Control)
	in := svc.GateInput{Run: "routes", Key: gate.Key, Revision: gate.Revision, Evidence: "old", Choice: "north", RequestID: "phone"}
	require.Equal(t, 409, phone(&in).Code)
	in.Evidence = gate.Evidence
	other := in
	other.Choice, other.RequestID = "south", "desktop"
	result := make(chan int, 1)
	go func() { result <- desktop(&other).Code }()
	a, b := phone(&in).Code, <-result
	require.ElementsMatch(t, []int{200, 409}, []int{a, b})
	winner := in
	if b == 200 {
		winner = other
	}
	// Discard both replies and reconcile using only a read.
	answered := read()
	require.Empty(t, answered.Control)
	require.NotNil(t, answered.Decision)
	require.Equal(t, winner.Choice, answered.Decision.Choice)
	require.Equal(t, "daemon-control", answered.Decision.Actor)
}

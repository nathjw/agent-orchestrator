package httpd

import (
	"context"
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
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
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

func TestAndroidInbox(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	ctx := t.Context()
	_, st := androidQueue(t)
	coordinator := androidRun(t, st)
	router := NewRouterWithControl(config.Config{}, discardLogger(), nil, APIDeps{HostID: "lab", Workflows: coordinator}, ControlDeps{})
	read := func(query string, status int) []svc.InboxEntry {
		t.Helper()
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", "/api/v1/inbox?"+query, nil))
		require.Equal(t, status, rr.Code, rr.Body.String())
		if status != 200 {
			return nil
		}
		var page struct {
			ActivitySnapshot string
			Entries          []svc.InboxEntry
			HasMore          bool
		}
		require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &page))
		require.NotNil(t, page.Entries)
		if query == "view=activity&project=survey&page=1" {
			require.Regexp(t, "^[0-9a-f]{32}:[0-9]+$", page.ActivitySnapshot)
			require.NotNil(t, page.Entries[0].ActivityVersion)
		} else {
			require.Empty(t, page.ActivitySnapshot)
		}
		require.False(t, page.HasMore)
		return page.Entries
	}
	read("view=attention&page=0", 400)
	read("view=attention&page=1&project=lab", 400)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "survey", Path: t.TempDir(), RegisteredAt: time.Now()}))
	now := time.Now().UTC()
	plan, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "survey", Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	_, _, err = st.AddSessionArtifacts(ctx, plan.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, now)
	require.NoError(t, err)
	wf, _, err := st.GetTaskWorkflow(ctx, plan.ID)
	require.NoError(t, err)
	for _, id := range []string{"first", "second"} {
		wf, err = st.DeliverPlanningResult(ctx, plan.ID, domain.PlanningDelivery{ExpectedRevision: wf.Revision, RequestID: id, Summary: "Ready", References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}}})
		require.NoError(t, err)
	}
	const attention = "view=attention&page=1"
	rows := read(attention, 200)
	require.Len(t, rows, 2)
	gate := rows[0]
	require.Equal(t, "gate", gate.Kind)
	require.Equal(t, "routes", gate.Run)
	require.Equal(t, "planning", rows[1].Kind)
	require.Equal(t, "survey", rows[1].Project)
	require.Equal(t, wf.Revision, rows[1].Revision)
	require.Equal(t, wf.PlanningResults[1].ID, rows[1].Ref)
	activity := read("view=activity&project=survey&page=1", 200)
	require.Len(t, activity, 1)
	require.Equal(t, string(plan.ID), activity[0].Task)
	coordinator.Human = func(context.Context, svc.Run) (string, error) { return "desktop", nil }
	require.NoError(t, coordinator.Decide(ctx, svc.Run{Root: "lab-1", ID: gate.Run}, svc.Decision{Choice: "north", Key: gate.Ref, Revision: gate.Revision, Evidence: gate.Evidence, RequestID: "desktop"}))
	require.Len(t, read(attention, 200), 1)
	_, err = taskworkflow.New(st, inboxEffects{}).Run(ctx, taskworkflow.Request{
		TaskID: plan.ID, RequestID: "desktop-accept", Command: domain.TaskComplete, Reason: "accepted", ExpectedRevision: wf.Revision,
	})
	require.NoError(t, err)
	require.Empty(t, read(attention, 200))
}

type inboxEffects struct{}

func (inboxEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}

func (inboxEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

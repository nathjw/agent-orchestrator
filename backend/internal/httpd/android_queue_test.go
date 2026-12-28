package httpd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

func androidQueue(t *testing.T) (*workqueue.Service, *sqlite.Store) {
	t.Helper()
	st := sqlitetest.MustOpen(t)
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return workqueue.New(workqueue.Deps{Store: st, Attachments: attachmentstore.New(t.TempDir()), Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		return domain.WorkQueueSettings{TaskType: domain.TaskImplementation, Mode: domain.SessionModeChat, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeBypassPermissions}}}, nil
	}}), st
}

type queueDevice func(string, string, string, int) []byte

func queueClients(t *testing.T) (*workqueue.Service, *sqlite.Store, queueDevice, queueDevice) {
	t.Helper()
	service, st, lan, phone, desktop := queueServer(t)
	return service, st, queueClient(t, lan, phone), queueClient(t, lan, desktop)
}

func queueServer(t *testing.T) (*workqueue.Service, *sqlite.Store, http.Handler, string, string) {
	t.Helper()
	t.Setenv("AO_DATA_DIR", t.TempDir())
	service, st := androidQueue(t)
	router := NewRouterWithControl(config.Config{}, discardLogger(), nil, APIDeps{HostID: "test-lab", WorkQueue: service}, ControlDeps{})
	lan := NewMobileLAN(router, "test-lab", 0, discardLogger())
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	lan.UseDeviceCredentials(devices, nil)
	device := func(name string) string {
		_, token, err := devices.Issue(name, name, time.Now())
		if err != nil {
			t.Fatal("test device unavailable")
		}
		return token
	}
	return service, st, lan.handler, device("android"), device("windows")
}

func queueClient(t *testing.T, lan http.Handler, token string) queueDevice {
	t.Helper()
	return func(method, path, body string, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/projects/lab/work-queue"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-AO-Expected-Host-ID", "test-lab")
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		lan.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s got %d, want %d", method, path, res.Code, status)
		}
		return res.Body.Bytes()
	}
}

func TestAndroidQueueLifecycle(t *testing.T) {
	_, st, phone, desktop := queueClients(t)
	read := func() domain.WorkQueueView {
		t.Helper()
		var v domain.WorkQueueView
		if err := json.Unmarshal(phone("GET", "", "", 200), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := read()
	phone("DELETE", "/lanes/"+v.Lanes[0].ID, "", 409)
	phone("POST", "/lanes", `{"name":"Survey","maxConcurrency":0}`, 400)
	phone("POST", "/lanes", `{"name":"Survey","maxConcurrency":1}`, 201)
	lane := read().Lanes[1]
	path := "/lanes/" + lane.ID
	phone("PUT", path, `{"name":"Field"}`, 200)
	phone("PUT", path+"/concurrency", `{"maxConcurrency":101}`, 400)
	phone("PUT", path+"/concurrency", `{"maxConcurrency":3}`, 200)
	desktop("PUT", path+"/paused", `{"paused":true}`, 200)
	phone("POST", "/items", fmt.Sprintf(`{"title":"Check trail","clientRequestId":"trail","laneId":%q,"prompt":"Check access"}`, lane.ID), 201)
	phone("DELETE", path, "", 409)
	phone("PUT", "", fmt.Sprintf(`{"revision":%d,"running":true}`, v.Queue.Revision), 202)
	v = read()
	if !v.Queue.Running || !v.Lanes[1].Paused || v.Lanes[1].Name != "Field" || v.Lanes[1].MaxConcurrency != 3 {
		t.Fatal("missing saved lane configuration")
	}
	now := time.Now().UTC()
	if _, ok, err := st.ClaimWorkQueueItem(t.Context(), "lab", "pause", "early", now); err != nil || ok {
		t.Fatal("admitted while paused")
	}
	phone("PUT", path+"/paused", `{"paused":false}`, 200)
	item, ok, err := st.ClaimWorkQueueItem(t.Context(), "lab", "claim", "dispatch", now)
	if err != nil || !ok {
		t.Fatal("admission failed", err)
	}
	phone("PUT", "", fmt.Sprintf(`{"revision":%d,"running":false}`, v.Queue.Revision), 202)
	if stopped := read(); stopped.Queue.Running || stopped.Items[0].State != "in_progress" {
		t.Fatal("stop lost the active slot")
	}
	// Supply the terminal fact without starting a real executor.
	item.State, item.Phase, item.Outcome, item.CompletedAt = "completed", "completed", "cancelled", &now
	if err := st.UpdateWorkQueueItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	phone("DELETE", path, "", 200)
	v = read()
	if len(v.Lanes) != 1 || len(v.Items) != 1 || v.Items[0].Outcome != "cancelled" || v.Items[0].LaneID == lane.ID {
		t.Fatal("history lost")
	}
	phone("GET", "/items/"+item.ID, "", 200)
	phone("POST", "/items/"+item.ID+"/retry", fmt.Sprintf(`{"revision":%d}`, v.Items[0].Revision), 409)
	phone("DELETE", "/items/"+item.ID+fmt.Sprintf("?revision=%d", v.Items[0].Revision), "", 409)
}

func TestAndroidQueueEditor(t *testing.T) {
	s, st, phone, desktop := queueClients(t)
	ctx := t.Context()
	view, err := s.View(ctx, "lab")
	if err != nil {
		t.Fatal(err)
	}
	lane := view.Lanes[0].ID
	phone("POST", "/lanes", `{"name":"Checks"}`, 201)
	view, err = s.View(ctx, "lab")
	if err != nil {
		t.Fatal(err)
	}
	other := view.Lanes[1].ID
	get := func(id string) domain.WorkQueueItem {
		t.Helper()
		var response struct{ Item domain.WorkQueueItem }
		if err := json.Unmarshal(phone("GET", "/items/"+id, "", 200), &response); err != nil {
			t.Fatal(err)
		}
		return response.Item
	}
	actor := domain.SessionRecord{ProjectID: "lab", Kind: domain.KindWorker, Mode: domain.SessionModeChat,
		CreatedAt: time.Now(), UpdatedAt: time.Now(), DisplayName: "Project planner"}
	actor.Metadata.WorkspacePath = t.TempDir()
	actor, err = st.CreateSession(ctx, actor)
	if err != nil {
		t.Fatal(err)
	}
	proposal, err := s.Raise(ctx, "lab", actor.ID, workqueue.AgentDraftInput{
		ClientRequestID: "proposal", Title: "Check", Description: "Proposed brief", LaneID: lane})
	if err != nil {
		t.Fatal(err)
	}
	first := get(proposal.ID)
	if !first.Draft || first.RaisedByAgent == nil || first.Revision != proposal.Revision {
		t.Fatal("proposal changed on open")
	}
	edit := func(device queueDevice, row domain.WorkQueueItem, title string, status int) {
		t.Helper()
		body := map[string]any{"title": title, "prompt": row.Prompt, "draft": row.Draft, "laneId": row.LaneID,
			"settings": row.Settings, "revision": row.Revision, "category": row.Category, "parallelisable": row.Parallelisable,
			"dependencyIds": row.DependencyIDs}
		var files []map[string]string
		for _, file := range row.Attachments {
			files = append(files, map[string]string{"path": file.Path})
		}
		if files != nil {
			body["attachments"] = files
		}
		if row.DependencyIDs == nil {
			body["dependencyIds"] = []string{}
		}
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		device("PUT", "/items/"+row.ID, string(b), status)
	}
	edit(phone, first, "Check access", 200)
	updated := get(first.ID)
	if !updated.Draft || !reflect.DeepEqual(updated.RaisedByAgent, first.RaisedByAgent) || updated.Revision != first.Revision+1 {
		t.Fatal("agent attribution or draft state changed")
	}
	create := fmt.Sprintf(`{"title":"Map","prompt":"Line one\nLine two","clientRequestId":"map","laneId":%q,
		"settings":{"taskType":"implementation","mode":"chat","lead":{"agent":"codex","agentConfig":{"model":"test","permissions":"auto","effort":"high"}},
		"autoMerge":true,"autoReview":true,"useMemories":true,"maxCostUsd":43,
		"taskAgents":[{"name":"Survey","harness":"codex","agentConfig":{"model":"test","permissions":"accept-edits"}}],
		"reviewer":{"harness":"codex","agentConfig":{"permissions":"bypass-permissions","useMemories":false}},
		"additionalReviewers":[{"harness":"deepseek-harness","agentConfig":{"permissions":"default","useMemories":true}}]},
		"draft":true,"parallelisable":true,"category":"bug","dependencyIds":[%q],
		"attachments":[{"name":"brief.txt","mimeType":"text/plain","data":"YWJj"}]}`, other, first.ID)
	phone("POST", "/items", create, 201) // Drop the first acknowledgement.
	phone("POST", "/items", create, 201)
	row := get("wq-map")
	view, err = s.View(ctx, "lab")
	if err != nil || len(view.Items) != 2 || len(row.Attachments) != 1 || !row.Draft || row.LaneID != other ||
		len(row.DependencyIDs) != 1 || *row.Settings.MaxCostUSD != 43 || !reflect.DeepEqual(row, get(row.ID)) {
		t.Fatal("failed to preserve create or open")
	}
	require.Equal(t, domain.PermissionModeAuto, row.Settings.Lead.AgentConfig.Permissions)
	require.Equal(t, domain.PermissionModeAcceptEdits, row.Settings.TaskAgents[0].AgentConfig.Permissions)
	require.Equal(t, domain.PermissionModeBypassPermissions, row.Settings.Reviewer.AgentConfig.Permissions)
	require.Equal(t, domain.PermissionModeDefault, row.Settings.AdditionalReviewers[0].AgentConfig.Permissions)
	row.Settings.AdditionalReviewers[0].AgentConfig.Permissions = domain.PermissionModeAuto
	edit(phone, row, row.Title, 200)
	row.Revision++
	changed := get(row.ID)
	row.UpdatedAt = changed.UpdatedAt
	require.Equal(t, row, changed)
	edit(phone, row, "Revised", 200)
	next := get(row.ID)
	if next.Revision != row.Revision+1 || next.Title != "Revised" {
		t.Fatal("edit not saved")
	}
	row.Revision, row.Title, row.UpdatedAt = next.Revision, next.Title, next.UpdatedAt
	if !reflect.DeepEqual(row, next) {
		t.Fatal("title edit changed other fields")
	}
	updated.DependencyIDs = []string{row.ID}
	edit(phone, updated, "Cycle", 400)
	edit(desktop, next, "Desktop", 200)
	edit(phone, next, "Stale phone", 409)
	if get(row.ID).Title != "Desktop" {
		t.Fatal("lost desktop edit")
	}
	phone("POST", "/items", fmt.Sprintf(`{"title":"First","prompt":"Start","laneId":%q,"clientRequestId":"run"}`, lane), 201)
	pending := get("wq-run")
	edit(phone, pending, "Ready", 200)
	pending = get(pending.ID)
	phone("PUT", "", fmt.Sprintf(`{"revision":%d,"running":true}`, view.Queue.Revision), 202)
	now := time.Now().UTC()
	active, ok, err := st.ClaimWorkQueueItem(ctx, "lab", "claim", "dispatch", now)
	if err != nil || !ok || active.ID != pending.ID {
		t.Fatal("wrong admission", err)
	}
	edit(phone, pending, "Too late", 409)
	if get(pending.ID).Title != "Ready" {
		t.Fatal("admitted brief changed")
	}
	active.State, active.Phase, active.Outcome, active.CompletedAt = "completed", "completed", "cancelled", &now
	if err = st.UpdateWorkQueueItem(ctx, active); err != nil {
		t.Fatal(err)
	}
	row = get(row.ID)
	row.DependencyIDs = []string{active.ID}
	edit(phone, row, row.Title, 200)
	row = get(row.ID)
	if len(row.Dependencies) != 1 || row.Dependencies[0].Outcome != "cancelled" {
		t.Fatal("missing cancellation")
	}
	row.DependencyIDs = []string{}
	edit(phone, row, row.Title, 200)
	row = get(row.ID)
	require.Empty(t, row.DependencyIDs)
	require.True(t, row.Draft)
	row.Draft = false
	edit(phone, row, row.Title, 200)
	edit(desktop, row, "Racing approval", 409)
	promoted := get(row.ID)
	require.False(t, promoted.Draft)
	require.Equal(t, domain.ImplementationWorkflow, promoted.Settings.WorkflowRef)
	require.NotEmpty(t, promoted.Settings.WorkflowSnapshot)
	row.Settings.WorkflowRef, row.Settings.WorkflowSnapshot = promoted.Settings.WorkflowRef, promoted.Settings.WorkflowSnapshot
	require.Equal(t, row.Settings, promoted.Settings)
	promoted.Settings.Lead.AgentConfig.Permissions = domain.PermissionModeAcceptEdits
	edit(phone, promoted, promoted.Title, 200)
	pendingMap := get(row.ID)
	require.NotEmpty(t, pendingMap.Settings.WorkflowSnapshot)
	promoted.Settings.WorkflowSnapshot = pendingMap.Settings.WorkflowSnapshot
	require.Equal(t, promoted.Settings, pendingMap.Settings)
	claimed, ok, err := st.ClaimWorkQueueItem(ctx, "lab", "claim-map", "dispatch-map", time.Now().UTC())
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, row.ID, claimed.ID)
	require.Equal(t, promoted.Settings, claimed.Settings)
	edit(phone, get(row.ID), "Already started", 409)
	require.Equal(t, promoted.Settings, get(row.ID).Settings)
	after, err := s.View(ctx, "lab")
	require.NoError(t, err)
	require.Equal(t, view.Defaults, after.Defaults)
	require.Equal(t, domain.PermissionModeBypassPermissions, after.Defaults.Lead.AgentConfig.Permissions)
}

func TestAndroidQueueManagement(t *testing.T) {
	s, st, phone, desktop := queueClients(t)
	ctx := t.Context()
	get := func(id string) domain.WorkQueueItem {
		t.Helper()
		row, err := s.Item(ctx, "lab", id)
		if err != nil {
			t.Fatal(err)
		}
		return row
	}
	view := func() domain.WorkQueueView {
		t.Helper()
		v, err := s.View(ctx, "lab")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	main := view().Lanes[0].ID
	phone("POST", "/lanes", `{"name":"Review","maxConcurrency":1}`, 201)
	lane := view().Lanes[1].ID
	phone("PUT", "/lanes/"+lane+"/paused", `{"paused":true}`, 200)
	phone("POST", "/items", fmt.Sprintf(`{"clientRequestId":"base","laneId":%q,"draft":true,"title":"Base","prompt":"Check",
		"attachments":[{"name":"sample.txt","mimeType":"text/plain","data":"YWJj"}]}`, main), 201)
	dependent := fmt.Sprintf(`{"clientRequestId":"next","laneId":%q,"draft":false,"dependencyIds":["wq-base"],"title":"Next","prompt":"Follow"}`, main)
	phone("POST", "/items", dependent, 201)
	phone("POST", "/items", dependent, 201) // An identical retry after losing the reply.
	phone("POST", "/items", fmt.Sprintf(`{"clientRequestId":"later","laneId":%q,"draft":true,"title":"Later","prompt":"Wait"}`, lane), 201)
	move := func(device queueDevice, row domain.WorkQueueItem, dest, before, after string, status int) {
		t.Helper()
		device("POST", "/items/"+row.ID+"/move", fmt.Sprintf(`{"revision":%d,"laneId":%q,"beforeId":%q,"afterId":%q}`, row.Revision, dest, before, after), status)
	}
	base := get("wq-base")
	move(phone, base, lane, "wq-later", "", 200)
	base = get(base.ID)
	if base.Position >= get("wq-later").Position || len(base.Attachments) != 1 || len(base.Dependents) != 1 {
		t.Fatal("move lost order, file or dependency")
	}
	move(phone, base, lane, "", "wq-later", 200)
	base = get(base.ID)
	if base.Position <= get("wq-later").Position {
		t.Fatal("did not move down")
	}
	edit := func(row domain.WorkQueueItem, draft bool, status int) {
		t.Helper()
		phone("PUT", "/items/"+row.ID, fmt.Sprintf(`{"laneId":%q,"revision":%d,"title":"Reviewed","draft":%t,"prompt":"Check"}`, row.LaneID, row.Revision, draft), status)
	}
	edit(base, false, 200)
	edit(base, false, 409)
	phone("PUT", "", fmt.Sprintf(`{"running":true,"revision":%d}`, view().Queue.Revision), 202)
	if _, ok, err := st.ClaimWorkQueueItem(ctx, "lab", "early", "early", time.Now()); err != nil || ok {
		t.Fatal("paused or blocked work started")
	}
	base = get(base.ID)
	desktop("POST", "/items/wq-later/move", fmt.Sprintf(`{"revision":%d,"laneId":%q}`, get("wq-later").Revision, main), 200)
	move(phone, base, lane, "", "wq-later", 409)
	edit(base, true, 200)
	base = get(base.ID)
	if !base.Draft || len(base.Attachments) != 1 || len(base.Dependents) != 1 {
		t.Fatal("return lost saved work")
	}
	remove := func(row domain.WorkQueueItem, status int) {
		t.Helper()
		phone("DELETE", fmt.Sprintf("/items/%s?revision=%d", row.ID, row.Revision), "", status)
	}
	remove(base, 409)
	next := get("wq-next")
	phone("PUT", "/items/wq-next", fmt.Sprintf(`{"laneId":%q,"revision":%d,"title":"Next","prompt":"Follow","dependencyIds":[]}`, main, next.Revision), 200)
	remove(base, 200)
	phone("DELETE", "/lanes/"+lane, "", 200)
	next = get(next.ID)
	later := get("wq-later")
	active, ok, err := st.ClaimWorkQueueItem(ctx, "lab", "run", "run", time.Now())
	if err != nil || !ok || active.ID != next.ID {
		t.Fatal("eligible work not admitted")
	}
	remove(next, 409)
	move(phone, later, main, "", next.ID, 409)
	move(phone, later, main, next.ID, "", 409)
	if got := get(later.ID); got.Revision != later.Revision || got.Position != later.Position {
		t.Fatal("stale move changed queue")
	}
	phone("POST", "/items/wq-next/cancel", fmt.Sprintf(`{"revision":%d}`, next.Revision), 409)
	phone("POST", "/items/wq-next/cancel", fmt.Sprintf(`{"revision":%d}`, active.Revision), 202)
	if got := get(next.ID); !got.CancelRequested || got.Phase != "stopping" || got.State != "in_progress" {
		t.Fatal("cancellation released work early")
	}
	if v := view(); len(v.Lanes) != 1 || len(v.Items) != 2 {
		t.Fatal("unexpected queue or duplicate creation")
	}
}

func TestAndroidQueueReaderBindings(t *testing.T) {
	ctx := t.Context()
	s, st, phone, _ := queueClients(t)
	reader := flow.TaskAgentSettings{Model: "survey", Effort: "low", AccountID: "reviewed"}
	st.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, flow.Role) (flow.TaskAgentSettings, error) {
		return reader, nil
	})
	const ref = "lab.research-brief@3"
	source, err := os.ReadFile("../workflow/testdata/workflows-ui30-launch.yaml")
	require.NoError(t, err)
	_, err = st.EditWorkflow(ctx, "lab", "publish", "", flow.Definition{Ref: ref, Source: string(source)})
	require.NoError(t, err)

	view, err := s.View(ctx, "lab")
	require.NoError(t, err)
	settings := view.Defaults
	settings.TaskType, settings.WorkflowRef = domain.TaskPlanning, ref
	body := map[string]any{"title": "Compare", "prompt": "Compare", "laneId": view.Lanes[0].ID, "settings": settings,
		"attachments": []map[string]string{{"name": "notes.txt", "mimeType": "text/plain", "data": "YWJj"}},
		"draft":       true, "clientRequestId": "proposal"}
	payload := func() string {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		return string(data)
	}
	phone("POST", "/items", payload(), 201)
	draft, err := s.Item(ctx, "lab", "wq-proposal")
	require.NoError(t, err)
	require.True(t, draft.Draft)

	preview, err := st.EditWorkflowFor(ctx, "lab", "preview", "", flow.Definition{Ref: ref},
		&flow.ReviewerSelection{Worker: "codex", Launch: &flow.LaunchCheck{Task: domain.TaskPlanning, Queued: true, FileCount: 2, PromptProvided: true}})
	require.NoError(t, err)
	require.NotEmpty(t, preview.Readers)
	require.Nil(t, preview.Panel)
	require.NotEmpty(t, preview.ReaderKey)
	body["draft"], body["workflowReaderKey"], body["clientRequestId"] = false, preview.ReaderKey, "new"
	// A valid preview never substitutes for actual uploaded files or the brief.
	files := append(body["attachments"].([]map[string]string), map[string]string{"name": "study.txt", "mimeType": "text/plain", "data": "ZGVm"})
	for _, n := range []int{0, 1} {
		body["attachments"] = files[:n]
		require.Contains(t, string(phone("POST", "/items", payload(), 400)), "$.inputs.documents")
	}
	body["attachments"] = files
	body["prompt"] = "   "
	phone("POST", "/items", payload(), 400)
	phone("GET", "/items/wq-new", "", 404)
	body["prompt"] = "Compare"
	create := payload()
	delete(body, "clientRequestId")
	body["revision"] = draft.Revision
	promote := payload()
	for _, field := range []*string{&reader.AccountID, &reader.Model, &reader.Effort} {
		old := *field
		*field = "changed during upload"
		require.Contains(t, string(phone("POST", "/items", create, 409)), "WORKFLOW_READERS_CHANGED")
		require.Contains(t, string(phone("PUT", "/items/wq-proposal", promote, 409)), "WORKFLOW_READERS_CHANGED")
		phone("GET", "/items/wq-new", "", 404)
		unchanged, err := s.Item(ctx, "lab", draft.ID)
		require.NoError(t, err)
		require.Equal(t, draft, unchanged)
		*field = old
	}
	receipt := phone("POST", "/items", create, 201)
	phone("PUT", "/items/wq-proposal", promote, 200)
	for _, id := range []string{"wq-new", draft.ID} {
		saved, err := s.Item(ctx, "lab", id)
		require.NoError(t, err)
		require.False(t, saved.Draft)
		require.NotEmpty(t, saved.Settings.WorkflowSnapshot)
		require.Len(t, saved.Attachments, 2)
	}
	// Removing one file from a pending item cannot leave an executable revision.
	pendingBefore, err := s.Item(ctx, "lab", draft.ID)
	require.NoError(t, err)
	body["revision"], body["attachments"] = pendingBefore.Revision, files[:1]
	require.Contains(t, string(phone("PUT", "/items/wq-proposal", payload(), 400)), "$.inputs.documents")
	body["attachments"] = files

	// Replaying an accepted create returns the original receipt. A new edit
	// must still match the reader bindings, even after promotion.
	reader.Model = "changed again"
	require.JSONEq(t, string(receipt), string(phone("POST", "/items", create, 201)))
	pending, err := s.Item(ctx, "lab", draft.ID)
	require.NoError(t, err)
	body["revision"] = pending.Revision
	require.Contains(t, string(phone("PUT", "/items/wq-proposal", payload(), 409)), "WORKFLOW_READERS_CHANGED")
	unchanged, err := s.Item(ctx, "lab", draft.ID)
	require.NoError(t, err)
	require.Equal(t, pending, unchanged)
}

func TestAndroidQueueLaneUpdate(t *testing.T) {
	_, _, phone, desktop := queueClients(t)
	read := func() []domain.WorkQueueLane {
		t.Helper()
		var v domain.WorkQueueView
		require.NoError(t, json.Unmarshal(phone("GET", "", "", 200), &v))
		return v.Lanes
	}
	phone("POST", "/lanes", `{"name":"Build","maxConcurrency":1}`, 201)
	lane := read()[1]
	path := "/lanes/" + lane.ID
	update := func(l domain.WorkQueueLane, changes string, status int) {
		t.Helper()
		body, err := json.Marshal(map[string]any{"id": l.ID, "projectId": l.ProjectID, "name": l.Name, "createdAt": l.CreatedAt, "maxConcurrency": l.MaxConcurrency, "paused": l.Paused})
		require.NoError(t, err)
		reply := phone("PUT", path+"/settings", `{"reviewed":`+string(body)+","+changes+"}", status)
		if status == 409 {
			require.Contains(t, string(reply), `"code":"WORK_QUEUE_LANE_CHANGED"`)
		}
	}
	const save = `"name":"Checks","maxConcurrency":4`
	for _, invalid := range []string{`"name":"Checks"`, `"maxConcurrency":4`, `"name":"Checks","maxConcurrency":101`, `"name":"  ","maxConcurrency":4`, `"name":"Lane 1","maxConcurrency":4`, save + `,"paused":false`} {
		update(lane, invalid, 400)
		require.Equal(t, lane, read()[1])
	}
	wrong := lane
	wrong.ProjectID = "other"
	update(wrong, save, 400)
	wrong = lane
	wrong.ID = read()[0].ID
	update(wrong, save, 400)
	phone("PUT", path+"/settings", `{"reviewed":{},"paused":true}`, 400)
	for _, step := range []struct{ suffix, body string }{
		{"", `{"name":"Review"}`}, {"/concurrency", `{"maxConcurrency":3}`}, {"/paused", `{"paused":true}`},
	} {
		// The Windows credential uses the existing single-field routes after the phone read.
		desktop("PUT", path+step.suffix, step.body, 200)
		current := read()[1]
		require.NotEqual(t, lane, current)
		update(lane, save, 409)
		update(lane, `"paused":true`, 409)
		require.Equal(t, current, read()[1])
		lane = current
	}
	update(lane, save, 200)
	saved := read()[1]
	require.Equal(t, "Checks", saved.Name)
	require.Equal(t, 4, saved.MaxConcurrency)
	require.True(t, saved.Paused)
	update(lane, `"paused":false`, 409)
	update(saved, `"paused":false`, 200)
	saved.Paused = false
	require.Equal(t, saved, read()[1])
	desktop("DELETE", path, "", 200)
	update(saved, save, 409)
	update(saved, `"paused":true`, 409)
	require.Len(t, read(), 1)
}

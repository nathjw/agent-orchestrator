package controllers

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type draftHTTPFake struct {
	queueHTTPFake
	edit workqueuesvc.AgentDraftEdit
}

func (f *draftHTTPFake) ReadDraft(_ context.Context, p domain.ProjectID, id string, a domain.SessionID) (domain.WorkQueueItem, error) {
	f.calls++
	f.project = p
	f.id = id
	f.caller = a
	return domain.WorkQueueItem{ID: id, Draft: true, Revision: 7, Prompt: "full brief"}, f.err
}
func (f *draftHTTPFake) EditDraft(_ context.Context, p domain.ProjectID, id string, a domain.SessionID, in workqueuesvc.AgentDraftEdit) (workqueuesvc.AgentDraftEditResult, error) {
	f.calls++
	f.project = p
	f.id = id
	f.caller = a
	f.edit = in
	return workqueuesvc.AgentDraftEditResult{Item: domain.WorkQueueItem{ID: id, Revision: 8}, ChangedFields: []string{"title"}}, f.err
}
func (f *draftHTTPFake) DeleteDraft(_ context.Context, p domain.ProjectID, id string, a domain.SessionID, revision int64) (workqueuesvc.AgentDraftDeleteResult, error) {
	f.calls++
	f.project = p
	f.id = id
	f.caller = a
	return workqueuesvc.AgentDraftDeleteResult{ID: id, Revision: revision, Deleted: true}, f.err
}

func TestDraftHTTPStrictScopeAndDTO(t *testing.T) {
	f := &draftHTTPFake{}
	router := chi.NewRouter()
	router.Use(caller.Middleware)
	(&WorkQueueController{Svc: f}).Register(router)
	call := func(method, path, body string, trusted bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set(caller.Header, "agent")
		if trusted {
			req = req.WithContext(caller.WithAgentScope(req.Context(), "agent", "p"))
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	path := "/projects/p/work-queue/drafts/item"
	for _, field := range []string{
		`"workflowRef":null`, `"workflowRef":{}`, `"workflowRef":"team.build@1","workflowRef":"ao.implementation@1"`,
		`"workflowSnapshot":"digest"`, `"graph":{}`, `"workflowGraph":{}`, `"digest":"fake"`,
		`"settings":{}`, `"lead":{}`, `"autoReview":true`, `"autoMerge":true`, `"taskType":"planning"`,
		`"transition":null`, `"transition":true`, `"transition":"mark-pending","transition":"return-to-draft"`,
		`"draft":false`, `"approved":true`, `"launch":{}`, `"workflowRef":"ao.implementation@1"} {"draft":false`,
	} {
		for _, w := range []*httptest.ResponseRecorder{
			call("POST", "/projects/p/work-queue/raise", `{"clientRequestId":"trial","title":"Trial","description":"Brief",`+field+`}`, true),
			call("PUT", path, `{"revision":7,`+field+`}`, true),
		} {
			if w.Code != 400 || f.calls != 0 {
				t.Fatal(field, w.Code, w.Body.String())
			}
		}
	}
	w := call("POST", "/projects/p/work-queue/raise", `{"clientRequestId":"trial","title":"Trial","description":"Brief","transition":"mark-pending"}`, true)
	require.Equal(t, 400, w.Code)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		w := call(method, path, "", false)
		if w.Code != 403 || f.calls != 0 {
			t.Fatal("header spoof reached service", w.Code)
		}
	}
	for _, field := range []string{`"draft":false`, `"settings":{}`, `"callerSessionId":"agent"`, `"state":"pending"`, `"autoMerge":true`, `"title":null`, `"attachments":null`, `"category":null`, `"dependencyIds":null`, `"dependencyIds":"wq-a"`, `"dependencies":[]`, `"unknown":1`} {
		w := call("PUT", path, `{"revision":7,`+field+`}`, true)
		if w.Code != 400 || f.calls != 0 {
			t.Fatal(field, w.Code, w.Body.String())
		}
	}
	for _, query := range []string{"", "?revision=0", "?revision=7&revision=8", "?revision=7&draft=false"} {
		if w := call("DELETE", path+query, "", true); w.Code != 400 {
			t.Fatal(query, w.Code)
		}
	}
	if w := call("GET", path, "", true); w.Code != 200 || !strings.Contains(w.Body.String(), "full brief") {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := call("PUT", path, `{"revision":7,"title":"Changed"}`, true); w.Code != 200 || f.edit.Title == nil || *f.edit.Title != "Changed" || f.edit.Description != nil || f.edit.Attachments != nil || f.edit.DependencyIDs != nil {
		t.Fatal(w.Code, f.edit)
	}
	if w := call("PUT", path, `{"revision":7,"dependencyIds":["wq-a"]}`, true); w.Code != 200 || len(f.edit.DependencyIDs) != 1 || f.edit.DependencyIDs[0] != "wq-a" {
		t.Fatal(w.Code, f.edit)
	}
	if w := call("PUT", path, `{"revision":7,"dependencyIds":[]}`, true); w.Code != 200 || f.edit.DependencyIDs == nil || len(f.edit.DependencyIDs) != 0 {
		t.Fatal(w.Code, f.edit)
	}
	if f.project != "p" || f.id != "item" || f.caller != "agent" {
		t.Fatal("lost scope", f)
	}
	if w := call("DELETE", path+"?revision=7", "", true); w.Code != 200 || !strings.Contains(w.Body.String(), `"deleted":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	f.err = apierr.Conflict("WORK_QUEUE_CHANGED", "The queue changed", nil)
	if w := call("PUT", path, `{"revision":7,"title":"Changed"}`, true); w.Code != 409 || !strings.Contains(w.Body.String(), "WORK_QUEUE_CHANGED") {
		t.Fatal(w.Code, w.Body.String())
	}
}

type draftResolverBusy struct{ error }

func (draftResolverBusy) Code() int { return 5 } // SQLITE_BUSY

func TestDraftHTTPRaiseCompatibility(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	actor, err := st.CreateSession(ctx, domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	settings := domain.WorkQueueSettings{TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}}
	svc := workqueuesvc.New(workqueuesvc.Deps{Store: st, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return settings, nil }})
	router := chi.NewRouter()
	router.Use(caller.Middleware)
	(&WorkQueueController{Svc: svc}).Register(router)
	raise := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/projects/p/work-queue/raise", strings.NewReader(body))
		req.Header.Set(caller.Header, string(actor.ID))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(caller.WithAgentScope(ctx, string(actor.ID), "p")))
		return w
	}
	t.Run("legacy nullable retry", func(t *testing.T) {
		original := raise(`{"clientRequestId":"old","title":"Trial","description":"Brief"}`)
		require.Equal(t, 201, original.Code, original.Body.String())
		retry := raise(`{"clientRequestId":"old","title":"Trial","description":"Brief","attachments":null,"category":null}`)
		require.Equal(t, 201, retry.Code, retry.Body.String())
		require.JSONEq(t, original.Body.String(), retry.Body.String())
	})
	for _, example := range workflow.ExampleDefinitions() {
		if example.Ref == "team.research@1" {
			_, err := st.EditWorkflow(ctx, "p", "publish", "", example)
			require.NoError(t, err)
		}
	}
	for _, tc := range []struct {
		name, ref string
		failure   error
		status    int
		code      string
	}{
		{"unknown revision", "missing@1", nil, 400, "INVALID_WORK_QUEUE"},
		{"busy", "team.research@1", draftResolverBusy{errors.New("private busy details")}, 503, "SERVICE_UNAVAILABLE"},
		{"resolver failure", "team.research@1", errors.New("private resolver details"), 500, "WORK_QUEUE_FAILED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st.SetWorkflowAgentResolver(func(context.Context, domain.ProjectID, workflow.Role) (workflow.TaskAgentSettings, error) {
				return workflow.TaskAgentSettings{}, tc.failure
			})
			w := raise(`{"clientRequestId":"new","title":"Trial","description":"Brief","workflowRef":"` + tc.ref + `"}`)
			require.Equal(t, tc.status, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), tc.code)
			require.NotContains(t, w.Body.String(), "private")
			_, found, err := st.GetWorkQueueItem(ctx, "wq-new")
			require.NoError(t, err)
			require.False(t, found)
		})
	}
}

func TestAutomationInvocationCannotManageQueue(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}))
	a, err := st.CreateAutomation(ctx, domain.Automation{Target: domain.AutomationWorktree, ApprovalMode: domain.PermissionModeDefault, ID: "a", ProjectID: "p", DisplayName: "Worker", Prompt: "Summarize", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Enabled: true, NextRunAt: now, CreatedAt: now, UpdatedAt: now, RRuleText: "FREQ=DAILY", Timezone: "UTC"})
	require.NoError(t, err)
	run, _, err := st.CreateAutomationRun(ctx, domain.AutomationRun{ID: "r", AutomationID: a.ID, ScheduledFor: now, Status: domain.AutomationRunSpawning, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	seed := domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Harness: a.Harness, Mode: domain.SessionModeChat, CreatedAt: now, UpdatedAt: now}
	ordinary, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	seed.AutomationRunID = &run.ID
	_, err = st.CreateSession(ctx, seed)
	require.ErrorIs(t, err, domain.ErrSessionChanged)
	seed.AutomationInvocation = true
	worker, err := st.CreateSession(ctx, seed)
	require.NoError(t, err)
	settings := domain.WorkQueueSettings{TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeAuto}}}
	svc := workqueuesvc.New(workqueuesvc.Deps{Store: st, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return settings, nil }})
	in := workqueuesvc.AgentDraftInput{ClientRequestID: "ordinary", Title: "Trial", Description: "Brief"}
	item, err := svc.Raise(ctx, "p", ordinary.ID, in)
	require.NoError(t, err)
	scoped := caller.WithAgentScope(ctx, string(worker.ID), "p")
	_, err = svc.Raise(scoped, "p", ordinary.ID, in)
	require.Error(t, err)
	_, err = svc.Raise(ctx, "p", worker.ID, in)
	require.Error(t, err)
	transition := "mark-pending"
	_, err = svc.EditDraft(scoped, "p", item.ID, worker.ID, workqueuesvc.AgentDraftEdit{Revision: item.Revision, Transition: &transition})
	require.Error(t, err)
	item.Draft = false
	require.Error(t, st.TransitionWorkQueueDraft(ctx, &item, worker.ID))
	router := chi.NewRouter()
	router.Use(caller.Middleware)
	(&WorkQueueController{Svc: svc}).Register(router)
	path := "/projects/p/work-queue/drafts/" + item.ID
	for _, tc := range []struct{ method, path, body string }{
		{"GET", path, ""}, {"DELETE", path + "?revision=1", ""},
		{"PUT", path, `{"revision":1,"transition":"mark-pending"}`},
		{"PUT", path, `{"revision":1,"title":"forged"}`},
		{"POST", "/projects/p/work-queue/raise", `{"clientRequestId":"worker","title":"Trial","description":"Brief"}`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set(caller.Header, string(worker.ID))
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req.WithContext(scoped))
		require.Equal(t, 403, w.Code, w.Body.String())
	}
	saved, err := svc.ReadDraft(caller.WithAgentScope(ctx, string(ordinary.ID), "p"), "p", item.ID, ordinary.ID)
	require.NoError(t, err)
	require.True(t, saved.Draft)
	require.Equal(t, item.Revision, saved.Revision)
}

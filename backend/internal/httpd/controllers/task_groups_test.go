package controllers_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/go-chi/chi/v5"
)

func TestTaskGroupHTTP(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, ProjectID: "p", CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	r := chi.NewRouter()
	(&controllers.SessionsController{TaskGroups: st}).Register(r)
	call := func(method, path, body string, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "/projects/p/"+path, strings.NewReader(body)))
		if w.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	const create = `{"name":"  API   release  ","clientRequestId":"id"}`
	call("POST", "task-groups", `{"name":"  ","clientRequestId":"id"}`, 400)
	first := call("POST", "task-groups", create, 200)
	var g domain.TaskGroup
	if json.Unmarshal([]byte(first), &g) != nil || g.Name != "API   release" || g.ID == "" || g.Revision != 1 || g.ProjectID != "p" {
		t.Fatal(first)
	}
	if first != call("POST", "task-groups", create, 200) {
		t.Fatal("replay changed")
	}
	call("POST", "task-groups", `{"name":"api release","clientRequestId":"id2"}`, 400)
	call("POST", "task-groups", `{"name":"other","clientRequestId":"id"}`, 409)
	path := "task-groups/" + g.ID
	call("PUT", path, `{"revision":1,"name":"Desktop"}`, 200)
	call("PUT", path, `{"revision":1,"name":"Other"}`, 409)
	if !strings.Contains(call("GET", "task-groups", "", 200), "Desktop") {
		t.Fatal("missing group")
	}
	task := "tasks/" + string(rec.ID) + "/group"
	call("PUT", task, `{"revision":0}`, 400)
	call("PUT", task, `{"revision":0,"group":{"id":"`+g.ID+`","revision":1}}`, 409)
	call("PUT", task, `{"revision":0,"group":{"id":"`+g.ID+`","revision":2}}`, 200)
	call("GET", "task-groups/unknown/costs", "", 404)
	var summary controllers.TaskGroupCostsResponse
	response := call("GET", "task-groups/costs", "", 200)
	if json.Unmarshal([]byte(response), &summary) != nil || summary.ProjectID != "p" || len(summary.Groups) != 1 || summary.Groups[0].TaskCount != 1 || summary.Groups[0].ReportedCostUSD != nil || summary.Groups[0].Tasks != nil {
		t.Fatal(response)
	}
	detail := call("GET", path+"/costs", "", 200)
	if !strings.Contains(detail, `"taskId":"`+string(rec.ID)+`"`) || strings.Contains(detail, "reportedCostUsd") {
		t.Fatal(detail)
	}
	call("DELETE", path+"?revision=2", "", 409)
	call("PUT", task, `{"revision":1,"group":{"id":"","revision":0}}`, 200)
	if empty := call("GET", path+"/costs", "", 200); !strings.Contains(empty, `"reportedCostUsd":0`) {
		t.Fatal(empty)
	}
	call("DELETE", path+"?revision=1", "", 409)
	limit := path + "/cost-limit"
	for _, body := range []string{`{"revision":2}`, `{"maxCostUsd":0}`, `{"revision":2,"maxCostUsd":-1}`, `{"revision":2,"maxCostUsd":0.5}`, `{"revision":2,"maxCostUsd":1000000001}`} {
		call("PUT", limit, body, 400)
	}
	call("PUT", limit, `{"revision":2,"maxCostUsd":0}`, 200)
	call("PUT", limit, `{"revision":2,"maxCostUsd":null}`, 409)
	call("POST", path+"/resume", `{"revision":4}`, 409)
	if preview := call("GET", path+"/preview/"+string(rec.ID), "", 200); !strings.Contains(preview, `"wouldHold":true`) {
		t.Fatal(preview)
	}
	call("PUT", limit, `{"revision":4,"maxCostUsd":null}`, 200)
	call("DELETE", path+"?revision=6", "", 200)
	call("POST", "task-groups", create, 409)
}

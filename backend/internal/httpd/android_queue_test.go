package httpd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/mobilebridge"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func androidQueue(t *testing.T) (*workqueue.Service, *sqlite.Store) {
	t.Helper()
	st := sqlitetest.MustOpen(t)
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "lab", Path: t.TempDir(), RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return workqueue.New(workqueue.Deps{Store: st, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) {
		return domain.WorkQueueSettings{TaskType: domain.TaskImplementation, Mode: domain.SessionModeChat, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeBypassPermissions}}}, nil
	}}), st
}

func TestAndroidQueueLifecycle(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	service, st := androidQueue(t)
	router := NewRouterWithControl(config.Config{}, discardLogger(), nil, APIDeps{HostID: "test-lab", WorkQueue: service}, ControlDeps{})
	lan := NewMobileLAN(router, "test-lab", 0, discardLogger())
	devices, err := mobilebridge.LoadAccessDevices(mobilebridge.AccessDevicesPath(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	lan.UseDeviceCredentials(devices, nil)
	device := func(name string) func(string, string, string, int) []byte {
		_, token, err := devices.Issue(name, name, time.Now())
		if err != nil {
			t.Fatal("test device unavailable")
		}
		return func(method, path, body string, status int) []byte {
			t.Helper()
			req := httptest.NewRequest(method, "/api/v1/projects/lab/work-queue"+path, strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("X-AO-Expected-Host-ID", "test-lab")
			req.Header.Set("Content-Type", "application/json")
			res := httptest.NewRecorder()
			lan.handler.ServeHTTP(res, req)
			if res.Code != status {
				t.Fatalf("%s %s got %d, want %d", method, path, res.Code, status)
			}
			return res.Body.Bytes()
		}
	}
	phone, desktop := device("android"), device("windows")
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

package controllers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestWorkQueueHTTPShowsPersistedCompletedFollowupFailure(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	settings := domain.WorkQueueSettings{Mode: domain.SessionModeChat, AutoMerge: true, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeBypassPermissions}}}
	svc := workqueuesvc.New(workqueuesvc.Deps{Store: st, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return settings, nil }})
	queue, err := svc.View(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), "p", workqueuesvc.ItemInput{Title: "Retained task", ClientRequestID: "visible-error", Prompt: "Retained completed task", LaneID: queue.Lanes[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetRunning(t.Context(), "p", queue.Queue.Revision, true); err != nil {
		t.Fatal(err)
	}
	item, claimed, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", now)
	if err != nil || !claimed {
		t.Fatal("fixture not admitted", err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeChat, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	item.State, item.Phase, item.Outcome, item.LeadSessionID = "completed", "completed", "completed", lead.ID
	item.CompletedAt = &now
	if err := sqlitetest.SeedDelivery(t.Context(), st, item); err != nil {
		t.Fatal(err)
	}
	item, err = svc.Item(t.Context(), "p", item.ID)
	if err != nil {
		t.Fatal(err)
	}
	message := "Follow-up resume failed: uncertain delivery. Inspect the task lead and cancel the follow-up if needed."
	if changed, err := st.SetWorkQueueFollowupError(t.Context(), item, message, now); err != nil || !changed {
		t.Fatal("diagnostic not persisted", changed, err)
	}
	r := chi.NewRouter()
	(&WorkQueueController{Svc: svc}).Register(r)
	for _, path := range []string{"/projects/p/work-queue", "/projects/p/work-queue/items/" + item.ID} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusOK {
			t.Fatal(path, w.Code, w.Body.String())
		}
		var state, outcome, diagnostic string
		var completed *time.Time
		if path == "/projects/p/work-queue" {
			var body WorkQueueResponse
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || len(body.Items) != 1 {
				t.Fatal(body, err)
			}
			state, outcome, diagnostic, completed = body.Items[0].State, body.Items[0].Outcome, body.Items[0].Error, body.Items[0].CompletedAt
			if body.Queue.Error != "" {
				t.Fatal("item failure became project error", body.Queue.Error)
			}
		} else {
			var body WorkQueueItemResponse
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			state, outcome, diagnostic, completed = body.Item.State, body.Item.Outcome, body.Item.Error, body.Item.CompletedAt
		}
		if diagnostic != message || state != "completed" || outcome != "completed" || completed == nil || !completed.Equal(now) {
			t.Fatal("HTTP hid failure or changed successful history", path, w.Body.String())
		}
	}
}

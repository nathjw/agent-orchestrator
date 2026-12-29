package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	workqueuesvc "github.com/aoagents/agent-orchestrator/backend/internal/service/workqueue"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type followupRecoverySessions struct {
	*queueResumeSessions
	failure  error
	attempts int
}

func (s *followupRecoverySessions) StopAgents(ctx context.Context, in sessionsvc.StopAgentsRequest) (sessionsvc.StopAgentsResult, error) {
	s.attempts++
	if s.failure != nil {
		return sessionsvc.StopAgentsResult{}, s.failure
	}
	return s.queueResumeSessions.StopAgents(ctx, in)
}

func TestWorkQueueHTTPCompletedFollowupCancellationRecovery(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	sessions := &followupRecoverySessions{queueResumeSessions: &queueResumeSessions{Service: sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st}), store: st}, failure: errors.New("controller unavailable")}
	runtime := workqueuesvc.SessionRuntime{Store: st, Sessions: sessions, Coordination: coordination.New(coordination.Deps{Store: st})}
	settings := domain.WorkQueueSettings{Mode: domain.SessionModeTUI, AutoMerge: true, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeBypassPermissions}}}
	deps := workqueuesvc.Deps{Store: st, Runtime: runtime, Defaults: func(context.Context, domain.ProjectRecord) (domain.WorkQueueSettings, error) { return settings, nil }}
	svc := workqueuesvc.New(deps)
	queue, err := svc.View(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), "p", workqueuesvc.ItemInput{Title: "Retained task", ClientRequestID: "public-followup-recovery", Prompt: "Retain successful delivery", LaneID: queue.Lanes[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetRunning(t.Context(), "p", queue.Queue.Revision, true); err != nil {
		t.Fatal(err)
	}
	item, claimed, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", now)
	if err != nil || !claimed {
		t.Fatal("fixture not admitted", err)
	}
	lead, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, Mode: domain.SessionModeTUI, ClientRequestID: "work:" + domain.WorkQueueLeadRequestID(item.ID), Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	sessions.lead = lead.ID
	item.State, item.Phase, item.Outcome, item.LeadSessionID, item.CompletedAt = "completed", "completed", "completed", lead.ID, &now
	if err := sqlitetest.SeedDelivery(t.Context(), st, item); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	(&WorkQueueController{Svc: svc}).Register(router)
	readCard := func() domain.WorkQueueItemSummary {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/projects/p/work-queue", nil))
		var body WorkQueueResponse
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 || len(body.Items) != 1 {
			t.Fatal("public queue read", w.Code, w.Body.String(), err)
		}
		card := body.Items[0]
		if card.State != "completed" || card.Outcome != "completed" || card.CompletedAt == nil || !card.CompletedAt.Equal(now) || body.Queue.Error != "" {
			t.Fatal("recovery changed prior success/project state", body)
		}
		return card
	}
	if readCard().CanCancelFollowup {
		t.Fatal("historical completed delivery exposed a follow-up action")
	}
	lead.Activity.State = domain.ActivityActive
	lead.Metadata.ConversationCheckpointUnsettled = true
	if err := st.UpdateSession(t.Context(), lead); err != nil {
		t.Fatal(err)
	}
	q, _, err := st.GetWorkQueue(t.Context(), "p")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetRunning(t.Context(), "p", q.Revision, false); err != nil {
		t.Fatal(err)
	}
	reconcile := func() {
		t.Helper()
		if _, err := svc.Reconcile(t.Context(), "p"); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	card := readCard()
	if !card.CanCancelFollowup || !strings.Contains(card.Error, "Completed and choose Cancel follow-up") || sessions.attempts != 1 {
		t.Fatal("failure did not expose supported human recovery", card, sessions.attempts)
	}
	sessions.failure = nil
	reconcile()
	if sessions.attempts != 1 {
		t.Fatal("provider recovery bypassed explicit human intent")
	}
	action := func(name string, revision int64, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/projects/p/work-queue/items/"+item.ID+"/"+name, strings.NewReader(fmt.Sprintf(`{"revision":%d}`, revision))))
		if w.Code != want {
			t.Fatal("public action", name, w.Code, w.Body.String())
		}
	}
	action("retry", card.Revision, 409)
	action("cancel", card.Revision-1, 409)
	action("cancel", card.Revision, 202)
	sessions.failure = errors.New("cleanup still unavailable")
	reconcile()
	card = readCard()
	if !card.CancelRequested || !card.CanCancelFollowup || !card.FollowupFailed || sessions.attempts != 2 {
		t.Fatal("failed cleanup cannot be rearmed", card, sessions.attempts)
	}
	seq, err := st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		reconcile()
	}
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || sessions.attempts != 2 {
		t.Fatal("failed cleanup churned CDC/calls", seq, after, sessions.attempts, err)
	}
	// The same public action rearms cleanup after a daemon service replacement.
	svc = workqueuesvc.New(deps)
	router = chi.NewRouter()
	(&WorkQueueController{Svc: svc}).Register(router)
	action("cancel", card.Revision, 202)
	sessions.failure = nil
	reconcile()
	card = readCard()
	if card.CanCancelFollowup || card.FollowupFailed || !card.CancelRequested || sessions.attempts != 3 || card.Error == "" {
		t.Fatal("confirmed cleanup did not retire the action/preserve its reason", card, sessions.attempts)
	}
	saved, _, err := st.GetSession(t.Context(), lead.ID)
	if err != nil || saved.Activity.State != domain.ActivityExited || !saved.Metadata.ConversationCheckpointUnsettled {
		t.Fatal("cleanup falsified checkpoint or retained live controller", saved, err)
	}
	if queues, err := st.ListScheduledWorkQueues(t.Context()); err != nil || len(queues) != 1 || queues[0].ProjectID != "p" {
		t.Fatal("completed failure lost human-notice recovery after cleanup", queues, err)
	}
	seq, err = st.LatestSeq(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		reconcile()
	}
	if after, err := st.LatestSeq(t.Context()); err != nil || after != seq || sessions.attempts != 3 {
		t.Fatal("confirmed cleanup repeated", seq, after, sessions.attempts, err)
	}
	action("cancel", card.Revision, 409)
}

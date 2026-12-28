package controllers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// The fixture has no runtime and is already exited before lifecycle commands.
type planningRetryEffects struct{}

func (planningRetryEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (planningRetryEffects) StopMember(context.Context, domain.TaskOperation, domain.TaskStoppedMember) error {
	return nil
}

func TestPlanningDeliveryHTTPRetriesAfterCompletionAndHolds(t *testing.T) {
	for _, hold := range []string{"completed", "archived", "cost", "queue stopped"} {
		t.Run(hold, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			now := time.Now()
			if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			requestID := ""
			if hold == "queue stopped" {
				requestID = "work:" + domain.WorkQueueLeadRequestID("item")
			}
			root, err := st.CreateSession(t.Context(), domain.SessionRecord{ClientRequestID: requestID, ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = st.AddSessionArtifacts(t.Context(), root.ID, []domain.SessionArtifactRegistration{{Path: "plan.md"}}, now); err != nil {
				t.Fatal(err)
			}
			workflow := func() domain.TaskWorkflow {
				t.Helper()
				wf, found, err := st.GetTaskWorkflow(t.Context(), root.ID)
				if err != nil || !found {
					t.Fatalf("workflow: found=%v err=%v", found, err)
				}
				return wf
			}
			svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st})
			router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{})
			post := func(input domain.PlanningDelivery, status int, code string) {
				t.Helper()
				body, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				rr := httptest.NewRecorder()
				router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+string(root.ID)+"/workflow/deliver", bytes.NewReader(body)))
				if rr.Code != status || (code != "" && !strings.Contains(rr.Body.String(), code)) {
					t.Fatalf("delivery: status=%d body=%s; want %d %s", rr.Code, rr.Body.String(), status, code)
				}
			}
			input := domain.PlanningDelivery{RequestID: "delivery", ExpectedRevision: workflow().Revision, Summary: "Plan ready", References: []domain.PlanningReference{{Kind: "artifact", Reference: "plan.md"}}}
			post(input, http.StatusOK, "")
			receipt := workflow().PlanningResults[0]
			switch hold {
			case "completed", "archived":
				engine := taskworkflow.New(st, planningRetryEffects{})
				commands := []domain.TaskCommand{domain.TaskComplete}
				if hold == "archived" {
					commands = append(commands, domain.TaskArchive)
				}
				for _, cmd := range commands {
					_, err = engine.Run(t.Context(), taskworkflow.Request{TaskID: root.ID, RequestID: string(cmd), Command: cmd, Reason: "accepted", ExpectedRevision: workflow().Revision})
					if err != nil {
						t.Fatal(err)
					}
				}
			case "cost":
				limit := int64(0)
				if _, err = st.SetTaskCostLimit(t.Context(), root.ID, &limit); err != nil {
					t.Fatal(err)
				}
			case "queue stopped":
				if err = st.EnsureWorkQueue(t.Context(), "p", "lane", now); err != nil {
					t.Fatal(err)
				}
				settings := domain.WorkQueueSettings{TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "test", Permissions: domain.PermissionModeBypassPermissions}}}
				_, err = st.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: "item", ProjectID: "p", LaneID: "lane", Prompt: "Plan", Settings: settings, CreatedAt: now})
				if err != nil {
					t.Fatal(err)
				}
				q, _, err := st.GetWorkQueue(t.Context(), "p")
				if err != nil {
					t.Fatal(err)
				}
				q, err = st.SetWorkQueueRunning(t.Context(), "p", q.Revision, true, "ready", now)
				if err != nil {
					t.Fatal(err)
				}
				item, claimed, err := st.ClaimWorkQueueItem(t.Context(), "p", "attempt", "dispatch", now)
				if err != nil || !claimed {
					t.Fatalf("claim: %v %v", claimed, err)
				}
				item.LeadSessionID = root.ID
				if err = st.UpdateWorkQueueItem(t.Context(), item); err != nil {
					t.Fatal(err)
				}
				if _, err = st.SetWorkQueueRunning(t.Context(), "p", q.Revision, false, "ready", now); err != nil {
					t.Fatal(err)
				}
			}
			if blocked, err := st.TaskAgentInputBlocked(t.Context(), root.ID); err != nil || !blocked {
				t.Fatalf("fixture is not held: %v %v", blocked, err)
			}
			before := workflow()
			post(input, http.StatusOK, "") // Original revision and payload, as if the response was lost.
			changed := input
			changed.Summary = "Changed retry"
			post(changed, http.StatusConflict, "TASK_REQUEST_CONFLICT")
			fresh := input
			fresh.RequestID = "new-delivery"
			fresh.ExpectedRevision = before.Revision
			code := "TASK_EXECUTION_CLOSED"
			if hold == "cost" {
				code = "TASK_COST_LIMIT_REACHED"
			}
			if hold == "queue stopped" {
				code = "TASK_UNSETTLED"
			}
			post(fresh, http.StatusConflict, code)
			after := workflow()
			if after.Revision != before.Revision || after.Lifecycle != before.Lifecycle || len(after.PlanningResults) != 1 || after.PlanningResults[0].ID != receipt.ID {
				t.Fatalf("retry mutated task: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestSwitchToImplementationHTTP(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	now := time.Now()
	root, err := st.CreateSession(t.Context(), domain.SessionRecord{Harness: domain.HarnessCodex, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st})
	router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{})
	post := func(body string, status int, code string) {
		t.Helper()
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+string(root.ID)+"/workflow/implement", strings.NewReader(body)))
		if rr.Code != status || !strings.Contains(rr.Body.String(), code) {
			t.Fatalf("switch: status=%d body=%s; want %d %s", rr.Code, rr.Body.String(), status, code)
		}
	}
	before, err := svc.TaskWorkflow(t.Context(), root.ID)
	if err != nil {
		t.Fatal(err)
	}
	post(`{}`, http.StatusBadRequest, "INVALID_TASK_REVISION")
	post(`{"expectedRevision":1,"autoMerge":true}`, http.StatusBadRequest, "INVALID_TASK_REVISION")
	post(`{"expectedRevision":999}`, http.StatusConflict, "TASK_CHANGED")
	body, err := json.Marshal(map[string]int64{"expectedRevision": before.Revision})
	if err != nil {
		t.Fatal(err)
	}
	post(string(body), http.StatusOK, `"lifecycle":"open"`)
	post(string(body), http.StatusBadRequest, "TASK_TYPE_INELIGIBLE")
	got, ok, err := st.GetSession(t.Context(), root.ID)
	if err != nil || !ok || got.WorkflowRef != domain.ImplementationWorkflow || !got.TaskType.Eligibility().ImplementationReview {
		t.Fatal(got.TaskType, err)
	}
}

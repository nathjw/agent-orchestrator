package controllers_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestTaskAutoMergeRouterAllowsRevocationWhileHeld(t *testing.T) {
	for _, hold := range []string{"cost", "completed", "archived", "operation"} {
		t.Run(hold, func(t *testing.T) {
			st := sqlitetest.MustOpen(t)
			now := time.Now()
			rec, err := st.CreateSession(t.Context(), domain.SessionRecord{Kind: domain.KindWorker, AutoMergeEnabled: true, Metadata: domain.SessionMetadata{WorkspacePath: t.TempDir()}, Activity: domain.Activity{State: domain.ActivityExited}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			policy, err := st.TaskAutoMerge(t.Context(), rec.ID)
			if err != nil || !policy.Enabled {
				t.Fatal(policy, err)
			}
			if hold == "cost" {
				zero := int64(0)
				budget, err := st.SetTaskCostLimit(t.Context(), rec.ID, &zero)
				if err != nil {
					t.Fatal(err)
				}
				if err := st.ConfirmTaskCostStop(t.Context(), budget); err != nil {
					t.Fatal(err)
				}
			} else {
				commands := []domain.TaskCommand{domain.TaskComplete}
				if hold == "archived" {
					commands = append(commands, domain.TaskArchive)
				}
				for _, command := range commands {
					workflow, _, err := st.GetTaskWorkflow(t.Context(), rec.ID)
					if err != nil {
						t.Fatal(err)
					}
					op, _, err := st.BeginTaskOperation(t.Context(), rec.ID, string(command), command, "accepted", workflow.Revision, now)
					if err != nil {
						t.Fatal(err)
					}
					if hold == "operation" {
						break
					}
					phases := []domain.TaskOperationPhase{domain.TaskOperationDraining}
					if command == domain.TaskComplete {
						phases = append(phases, domain.TaskOperationStopping)
					}
					phases = append(phases, domain.TaskOperationCommitting)
					for _, phase := range phases {
						op, err = st.AdvanceTaskOperation(t.Context(), op.ID, op.Revision, phase, "test", now)
						if err != nil {
							t.Fatal(err)
						}
						if phase == domain.TaskOperationStopping {
							members, err := st.ListTaskOperationMembers(t.Context(), op.ID)
							if err != nil {
								t.Fatal(err)
							}
							for _, member := range members {
								if err := st.ConfirmTaskMemberStopped(t.Context(), member, op.Revision); err != nil {
									t.Fatal(err)
								}
							}
						}
					}
					if _, err := st.CommitTaskOperation(t.Context(), op.ID, op.Revision, now); err != nil {
						t.Fatal(err)
					}
				}
			}
			router := httpd.NewRouterWithControl(config.Config{}, nil, nil, httpd.APIDeps{Sessions: guardedBudgetSessions{blocked: st}, TaskAutoMerge: st}, httpd.ControlDeps{})
			request := func(path, body string, status int, code string) {
				t.Helper()
				w := httptest.NewRecorder()
				router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/sessions/"+string(rec.ID)+path, strings.NewReader(body)))
				if w.Code != status || code != "" && !strings.Contains(w.Body.String(), code) {
					t.Fatalf("%s %s: %d %s", path, body, w.Code, w.Body.String())
				}
			}
			body := fmt.Sprintf(`{"enabled":false,"revision":%d}`, policy.Revision)
			request("/auto-merge", `{}`, 400, "INVALID_AUTO_MERGE")
			// Execution and neighboring routes remain fenced, as does granting permission.
			request("/send", body, 409, "TASK_AGENT_READ_ONLY")
			request("/auto-merge/extra", body, 409, "TASK_AGENT_READ_ONLY")
			request("/auto-merge", fmt.Sprintf(`{"enabled":true,"revision":%d}`, policy.Revision), 409, "TASK_AGENT_READ_ONLY")
			if hold == "operation" {
				request("/auto-merge", body, 409, "TASK_OPERATION_ACTIVE")
			} else {
				request("/auto-merge", fmt.Sprintf(`{"enabled":false,"revision":%d}`, policy.Revision+1), 409, "AUTO_MERGE_CONFLICT")
				request("/auto-merge", body, 200, "")
			}
			saved, err := st.TaskAutoMerge(t.Context(), rec.ID)
			if err != nil || saved.Enabled != (hold == "operation") {
				t.Fatalf("saved permission: %+v %v", saved, err)
			}
		})
	}
}

func TestTaskAutoMergeRouterCannotRevokeQueuePolicy(t *testing.T) {
	st := sqlitetest.MustOpen(t)
	now := time.Now()
	if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "queue", Path: t.TempDir(), RegisteredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.EnsureWorkQueue(t.Context(), "queue", "lane", now); err != nil {
		t.Fatal(err)
	}
	settings := domain.WorkQueueSettings{AutoMerge: true, Lead: domain.RoleOverride{Harness: domain.HarnessCodex, AgentConfig: domain.AgentConfig{Model: "fixture", Permissions: domain.PermissionModeAuto}}, Mode: domain.SessionModeChat}
	item, err := st.CreateWorkQueueItem(t.Context(), domain.WorkQueueItem{ID: "item", CreationHash: "hash", ProjectID: "queue", LaneID: "lane", Prompt: "work", Settings: settings, CreatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "queue", Kind: domain.KindWorker, ClientRequestID: "work:queue-lead-" + item.ID, AutoMergeEnabled: true, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	policy, err := st.TaskAutoMerge(t.Context(), rec.ID)
	if err != nil || policy.Owner != "queue" || !policy.Enabled {
		t.Fatal(policy, err)
	}
	router := httpd.NewRouterWithControl(config.Config{}, nil, nil, httpd.APIDeps{Sessions: guardedBudgetSessions{blocked: st}, TaskAutoMerge: st}, httpd.ControlDeps{})
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodPut, "/api/v1/sessions/"+string(rec.ID)+"/auto-merge", strings.NewReader(fmt.Sprintf(`{"enabled":false,"revision":%d}`, policy.Revision))))
	if w.Code != 409 || !strings.Contains(w.Body.String(), "AUTO_MERGE_CONFLICT") {
		t.Fatal(w.Code, w.Body.String())
	}
	saved, err := st.TaskAutoMerge(t.Context(), rec.ID)
	if err != nil || saved != policy {
		t.Fatalf("queue policy changed: %+v %v", saved, err)
	}
}

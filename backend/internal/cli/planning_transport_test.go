package cli

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
	sessionsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestPlanningDeliveryCLIThroughScopedTransport(t *testing.T) {
	for _, filesystem := range []bool{false, true} {
		t.Run(map[bool]string{false: "socket", true: "filesystem"}[filesystem], func(t *testing.T) {
			cfg := setConfigEnv(t)
			// Keep the Unix socket path short, even under long Go test names.
			dir, err := os.MkdirTemp("", "ao-plan-cli-")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			t.Setenv("AO_DATA_DIR", dir)
			if err := runfile.Write(cfg.runFile, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			st := sqlitetest.MustOpenAt(t, dir)
			now := time.Now()
			if err := st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: now}); err != nil {
				t.Fatal(err)
			}
			root, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeTUI, Activity: domain.Activity{State: domain.ActivityIdle}, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("AO_SESSION_ID", string(root.ID))
			t.Setenv("AO_PROJECT_ID", "p")
			artifactDir := filepath.Join(dir, "artifacts", string(root.ID))
			if err := os.MkdirAll(artifactDir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(artifactDir, "plan.md"), []byte("Synthetic plan"), 0600); err != nil {
				t.Fatal(err)
			}
			svc := sessionsvc.NewWithDeps(sessionsvc.Deps{Store: st, DataDir: dir})
			router := httpd.NewRouterWithControl(config.Config{}, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, httpd.APIDeps{Sessions: svc}, httpd.ControlDeps{})
			b, err := agentcli.New(dir, st)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = b.Close() })
			env, err := b.Env(t.Context(), agentcli.Principal{SessionID: string(root.ID), ProjectID: "p"})
			if err != nil {
				t.Fatal(err)
			}
			for k, v := range env {
				t.Setenv(k, v)
			}
			if filesystem {
				t.Setenv(agentcli.EnvSocket, filepath.Join(dir, "missing.sock"))
			}
			var mu sync.Mutex
			var requests []string
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				done <- b.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					mu.Lock()
					requests = append(requests, r.Method+" "+r.URL.Path)
					mu.Unlock()
					router.ServeHTTP(w, r)
				}))
			}()
			t.Cleanup(func() {
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(5 * time.Second):
					t.Error("broker did not shut down")
				}
			})
			deps := Deps{ProcessAlive: func(int) bool { t.Error("scoped CLI probed host PID"); return false }}
			workflow := func() domain.TaskWorkflow {
				t.Helper()
				wf, found, err := st.GetTaskWorkflow(t.Context(), root.ID)
				if err != nil || !found {
					t.Fatalf("workflow: %v %v", found, err)
				}
				return wf
			}
			if out, _, err := executeCLI(t, deps, "artifact", "add", "plan.md"); err != nil {
				t.Fatalf("register: %s %v", out, err)
			}
			before := workflow()
			if before.OutputReady || len(before.PlanningResults) != 0 {
				t.Fatalf("registration delivered results: %+v", before)
			}
			if _, _, err := executeCLI(t, deps, "session", "workflow", string(root.ID), "deliver", "--revision", strconv.FormatInt(before.Revision+1, 10), "--summary", "Stale plan", "--artifact", "plan.md"); err == nil || !strings.Contains(err.Error(), "TASK_CHANGED") {
				t.Fatalf("stale revision: %v", err)
			}
			implementation, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker, TaskType: domain.TaskImplementation, Mode: domain.SessionModeTUI, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				t.Fatal(err)
			}
			implEnv, err := b.Env(t.Context(), agentcli.Principal{SessionID: string(implementation.ID), ProjectID: "p"})
			if err != nil {
				t.Fatal(err)
			}
			// An owned implementation task reaches the service, which still refuses planning delivery.
			for k, v := range implEnv {
				t.Setenv(k, v)
			}
			if filesystem {
				t.Setenv(agentcli.EnvSocket, filepath.Join(dir, "missing.sock"))
			}
			if _, _, err := executeCLI(t, deps, "session", "workflow", string(implementation.ID), "deliver", "--summary", "Wrong task type", "--artifact", "plan.md"); err == nil || !strings.Contains(err.Error(), "TASK_TYPE_INELIGIBLE") {
				t.Fatalf("implementation delivery: %v", err)
			}
			for k, v := range env {
				t.Setenv(k, v)
			}
			if filesystem {
				t.Setenv(agentcli.EnvSocket, filepath.Join(dir, "missing.sock"))
			}
			// The service still rejects a syntactically valid but unregistered reference.
			if _, _, err := executeCLI(t, deps, "session", "workflow", string(root.ID), "deliver", "--request-id", "invalid", "--summary", "Invalid", "--artifact", "missing.md"); err == nil || !strings.Contains(err.Error(), "INVALID_PLANNING_RESULT") {
				t.Fatalf("unregistered reference: %v", err)
			}
			mu.Lock()
			requests = nil
			mu.Unlock()
			out, _, err := executeCLI(t, deps, "session", "workflow", string(root.ID), "deliver", "--request-id", "delivery", "--summary", "Plan ready", "--artifact", "plan.md")
			if err != nil {
				t.Fatalf("deliver: %s %v", out, err)
			}
			var result struct {
				Task domain.TaskWorkflow `json:"task"`
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			path := "/api/v1/sessions/" + string(root.ID) + "/workflow"
			mu.Lock()
			got := append([]string(nil), requests...)
			mu.Unlock()
			if !reflect.DeepEqual(got, []string{"GET " + path, "POST " + path + "/deliver"}) {
				t.Fatalf("delivery requests: %v", got)
			}
			after := workflow()
			if !result.Task.OutputReady || !after.OutputReady || len(after.PlanningResults) != 1 || after.Lifecycle != domain.TaskOpen || after.CompletedAt != nil || after.CompletionReason != "" || after.Operation != nil || after.Epoch != before.Epoch {
				t.Fatalf("delivery accepted or failed to record: %+v", after)
			}
			refs := after.PlanningResults[0].References
			if len(refs) != 1 || refs[0].Reference != "plan.md" || refs[0].ArtifactID == "" || refs[0].SessionID != root.ID || refs[0].ProjectID != "p" {
				t.Fatalf("registered reference not resolved: %+v", refs)
			}
			for _, args := range [][]string{
				{"session", "workflow", string(root.ID), "complete", "--reason", "accepted"},
				{"session", "workflow", string(root.ID), "archive"},
			} {
				if _, _, err := executeCLI(t, deps, args...); err == nil || !strings.Contains(err.Error(), "AGENT_CLI_SCOPE") {
					t.Fatalf("lifecycle mutation: %v", err)
				}
			}
			if final := workflow(); !reflect.DeepEqual(final, after) {
				t.Fatalf("denied lifecycle mutation changed workflow: %+v", final)
			}
		})
	}
}

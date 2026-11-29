package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/daemonmeta"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/runfile"
)

type cliTransportStore struct{}

func (cliTransportStore) GetSession(_ context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	return domain.SessionRecord{ID: id, ProjectID: "p", Kind: domain.KindOrchestrator}, true, nil
}
func (cliTransportStore) GetReviewByID(context.Context, string) (domain.Review, bool, error) {
	return domain.Review{ID: "review", SessionID: "lead"}, true, nil
}
func (cliTransportStore) GetReviewRun(context.Context, string) (domain.ReviewRun, bool, error) {
	return domain.ReviewRun{ID: "run", ReviewID: "review", SessionID: "lead"}, true, nil
}
func (cliTransportStore) GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error) {
	return domain.CoordinationWork{ID: "work", CallerSessionID: "lead"}, true, nil
}
func (cliTransportStore) GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error) {
	return domain.WorkQueueItem{ID: "item", ProjectID: "p", OrchestratorID: "lead"}, true, nil
}

func cliTransportFixture(t *testing.T, review bool) (*agentcli.Broker, map[string]string, *atomic.Int32) {
	t.Helper()
	dir, err := os.MkdirTemp("", "ao-cli-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = setConfigEnv(t)
	t.Setenv("AO_DATA_DIR", dir)
	t.Setenv("AO_SESSION_ID", "lead")
	t.Setenv("AO_PROJECT_ID", "p")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := runfile.Write(cfg.RunFilePath, runfile.Info{PID: os.Getpid(), Port: 1, StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	b, err := agentcli.New(dir, cliTransportStore{})
	if err != nil {
		t.Fatal(err)
	}
	p := agentcli.Principal{SessionID: "lead", ProjectID: "p"}
	if review {
		p.ReviewID = "review"
	}
	env, err := b.Env(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range env {
		t.Setenv(key, value)
	}
	calls := &atomic.Int32{}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- b.Serve(ctx, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/healthz", "/readyz":
				status := "ok"
				if r.URL.Path == "/readyz" {
					status = "ready"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "service": daemonmeta.ServiceName, "pid": os.Getpid()})
			case "/api/v1/projects/p/work-queue/drafts/item":
				switch r.Method {
				case http.MethodGet:
					_, _ = io.WriteString(w, `{"item":{"id":"item","revision":7,"prompt":"Full draft","attachments":[]}}`)
				case http.MethodPut:
					var body struct {
						Description string                 `json:"description"`
						Attachments []queueDraftAttachment `json:"attachments"`
						Revision    int64                  `json:"revision"`
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Description != "Sandbox brief" || body.Revision != 7 || len(body.Attachments) != 1 || body.Attachments[0].Data == "" {
						t.Error("draft upload lost content", body, err)
					}
					calls.Add(1)
					_, _ = io.WriteString(w, `{"item":{"id":"item","revision":8}}`)
				}
			case "/api/v1/work-queue/items/item/inspect":
				_, _ = io.WriteString(w, `{"item":{"id":"item"},"workflow":"commit, push and track its PR"}`)
			case "/api/v1/sessions/lead/reviews/submit":
				calls.Add(1)
				var body submitReviewRequest
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Reviews) != 1 || body.Reviews[0].GithubReviewID != "123" {
					t.Error("review result changed", err)
				}
				_, _ = io.WriteString(w, `{"review":{"id":"run","verdict":"approved"},"reviews":[{"id":"run","verdict":"approved"}]}`)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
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
			t.Error("CLI fixture did not shut down")
		}
	})
	return b, env, calls
}

func TestAccountListFixtureIgnoresInheritedAgentConnection(t *testing.T) {
	cliTransportFixture(t, false)
	if _, enabled, err := agentcli.Client(os.Getenv); err != nil || !enabled {
		t.Fatal("synthetic parent connection was not enabled")
	}

	out, state, err := runAccountCLI(t, "completed", "account", "ls", "--json")
	if err != nil {
		t.Fatalf("account fixture request failed: %v", err)
	}
	if len(state.requests) != 1 || state.requests[0] != "GET /api/v1/agents/accounts" {
		t.Fatal("account listing did not use the fixture HTTP server")
	}
	var response agentAccountsResponse
	if err := json.Unmarshal([]byte(out), &response); err != nil || len(response.Accounts) != 3 {
		t.Fatal("account listing did not return the fixture response")
	}
	for _, key := range agentcli.EnvKeys {
		if os.Getenv(key) != "" {
			t.Errorf("fixture retained parent connection variable %s", key)
		}
	}
}

func TestAgentCLIBypassesHiddenPIDAndUsesExistingReviewAPI(t *testing.T) {
	_, _, calls := cliTransportFixture(t, true)
	deps := Deps{ProcessAlive: func(int) bool { t.Fatal("agent command probed the host PID"); return false }, In: strings.NewReader(`{"reviews":[{"runId":"run","verdict":"approved","githubReviewId":"123"}]}`)}
	out, stderr, err := executeCLI(t, deps, "review", "submit", "lead", "--reviews", "-")
	if err != nil || stderr != "" || !strings.Contains(out, "recorded") || calls.Load() != 1 {
		t.Fatal(out, stderr, err, calls.Load())
	}
	status, _, err := executeCLI(t, deps, "status", "--json")
	if err != nil || !strings.Contains(status, `"state": "ready"`) {
		t.Fatal(status, err)
	}
	for _, command := range [][]string{{"stop"}, {"daemon"}, {"triage"}, {"remote-host", "status"}} {
		if _, _, err := executeCLI(t, deps, command...); err == nil || !strings.Contains(err.Error(), "host management") {
			t.Fatal("agent could control host", command, err)
		}
	}
}

func TestAgentCLIInspectionWorksThroughFilesystemFallback(t *testing.T) {
	_, env, _ := cliTransportFixture(t, false)
	t.Setenv(agentcli.EnvSocket, filepath.Join(filepath.Dir(env[agentcli.EnvMailbox]), "unavailable.sock"))
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return false }}, "work-queue", "inspect", "item")
	if err != nil || !strings.Contains(out, "commit, push and track its PR") {
		t.Fatal(out, err)
	}
}

// TestAgentCLILinuxSandbox exercises real Codex sandboxing without model calls.
// Run explicitly with AO_CLI_LIVE_CODEX and a freshly built AO_CLI_TEST_BINARY.
func TestAgentCLILinuxSandbox(t *testing.T) {
	codex, binary := os.Getenv("AO_CLI_LIVE_CODEX"), os.Getenv("AO_CLI_TEST_BINARY")
	if runtime.GOOS != "linux" || codex == "" || binary == "" {
		t.Skip("explicit Linux sandbox fixture is not configured")
	}
	for _, review := range []bool{false, true} {
		t.Run(map[bool]string{false: "isolated_worker", true: "readonly_reviewer"}[review], func(t *testing.T) {
			_, env, calls := cliTransportFixture(t, review)
			network := fmt.Sprintf("permissions.ao-cli-test.network.enabled=%t", review)
			args := []string{"sandbox", "-P", "ao-cli-test", "-C", t.TempDir(), "-c", `permissions.ao-cli-test.extends=":read-only"`, "-c", network}
			if !review {
				quoted, _ := json.Marshal(env[agentcli.EnvMailbox])
				args = append(args, "-c", "permissions.ao-cli-test.filesystem={"+string(quoted)+`="write"}`)
			}
			command := "exec \"$AO_CLI_TEST_BINARY\" work-queue inspect item"
			if review {
				command = `printf '%s' '{"reviews":[{"runId":"run","verdict":"approved","githubReviewId":"123"}]}' | "$AO_CLI_TEST_BINARY" review submit lead --reviews -`
			}
			args = append(args, "--", "/bin/sh", "-c", command)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, codex, args...)
			cmd.Env = os.Environ()
			out, err := cmd.CombinedOutput()
			if err != nil || review && calls.Load() != 1 || !review && !strings.Contains(string(out), "commit, push and track its PR") {
				t.Fatalf("real sandbox CLI: %s: %v", out, err)
			}
		})
	}
}

func TestAgentCLIDraftFilesThroughFilesystemFallback(t *testing.T) {
	_, env, calls := cliTransportFixture(t, false)
	t.Setenv(agentcli.EnvSocket, filepath.Join(filepath.Dir(env[agentcli.EnvMailbox]), "unavailable.sock"))
	file := filepath.Join(t.TempDir(), "brief.txt")
	if err := os.WriteFile(file, []byte("Sandbox brief"), 0600); err != nil {
		t.Fatal(err)
	}
	deps := Deps{ProcessAlive: func(int) bool { t.Fatal("scoped draft command probed PID"); return false }}
	out, _, err := executeCLI(t, deps, "work-queue", "read", "item")
	if err != nil || !strings.Contains(out, "Full draft") {
		t.Fatal(out, err)
	}
	out, _, err = executeCLI(t, deps, "work-queue", "edit", "item", "--revision", "7", "--description-file", file, "--attach", file)
	if err != nil || calls.Load() != 1 || !strings.Contains(out, `"revision": 8`) {
		t.Fatal(out, err, calls.Load())
	}
}

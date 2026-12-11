package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTaskAgentCreateUsesParentProject(t *testing.T) {
	for _, project := range []string{"parent-project", ""} {
		for _, notify := range []string{"none", "on-completion"} {
			t.Run(project+"/"+notify, func(t *testing.T) {
				cfg := setConfigEnv(t)
				t.Setenv("AO_SESSION_ID", "caller")
				t.Setenv("AO_PROJECT_ID", "wrong-project")
				var requests []string
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests = append(requests, r.Method+" "+r.URL.Path)
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api/v1/sessions/parent":
						_, _ = fmt.Fprintf(w, `{"session":{"id":"parent","projectId":%q}}`, project)
					case "/api/v1/sessions", "/api/v1/work-requests":
						var request struct {
							spawnRequest
							TaskParentID string `json:"taskParentId"`
						}
						if notify == "on-completion" {
							var work workAPIRequest
							if err := json.NewDecoder(r.Body).Decode(&work); err != nil {
								t.Error(err)
							}
							if work.CallerSessionID != "caller" || work.RequestID != "create-test" || work.Operation != "spawn" || work.NotificationPolicy != notify {
								t.Errorf("work request: %+v", work)
							}
							if err := json.Unmarshal(work.Spawn, &request); err != nil {
								t.Error(err)
							}
						} else if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
							t.Error(err)
						}
						if request.ProjectID != project || request.TaskParentID != "parent" || request.Model != "test-model" || request.Prompt != "Test" {
							t.Errorf("spawn scope or tuning lost: %+v", request)
						}
						if notify == "on-completion" {
							_, _ = io.WriteString(w, `{"request":{"id":"create-test","targetSessionId":"extra","phase":"running"}}`)
						} else {
							_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
						}
					case "/api/v1/sessions/extra":
						_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
					default:
						t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
						http.NotFound(w, r)
					}
				}))
				t.Cleanup(srv.Close)
				writeRunFileFor(t, cfg, srv)
				args := []string{"task-agent", "create", "parent", "--name", "Test", "--model", "test-model", "--prompt", "Test", "--notify", notify}
				wantRequests := "GET /api/v1/sessions/parent,POST /api/v1/sessions"
				if notify == "on-completion" {
					args = append(args, "--request-id", "create-test")
					wantRequests = "GET /api/v1/sessions/parent,POST /api/v1/work-requests,GET /api/v1/sessions/extra"
				}
				out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
				if err != nil || !strings.Contains(out, "extra") {
					t.Fatalf("out=%s err=%v", out, err)
				}
				if strings.Join(requests, ",") != wantRequests {
					t.Fatalf("requests=%v; want %s", requests, wantRequests)
				}
			})
		}
	}
}

func TestTaskAgentCreateStopsWhenParentLookupFails(t *testing.T) {
	for _, notify := range []string{"none", "on-completion"} {
		t.Run(notify, func(t *testing.T) {
			cfg := setConfigEnv(t)
			t.Setenv("AO_SESSION_ID", "caller")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/sessions/parent" {
					t.Errorf("creation attempted without resolving parent: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"code":"AGENT_CLI_SCOPE","message":"session is outside this agent's project or standalone task","requestId":"parent-test"}`)
			}))
			t.Cleanup(srv.Close)
			writeRunFileFor(t, cfg, srv)
			_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "task-agent", "create", "parent", "--name", "Test", "--prompt", "Test", "--notify", notify)
			if ExitCode(err) != 1 || !strings.Contains(err.Error(), "AGENT_CLI_SCOPE") || !strings.Contains(err.Error(), "parent-test") {
				t.Fatalf("parent lookup error lost: %v", err)
			}
		})
	}
}

func TestTaskAgentCLIUsesDaemonRoutesAndRetainsTuning(t *testing.T) {
	for _, tc := range []struct {
		args         []string
		method, path string
	}{{[]string{"list", "task-1"}, "GET", "/api/v1/sessions/task-1/task-agents"}, {[]string{"terminal-history", "extra-2"}, "GET", "/api/v1/sessions/extra-2/task-agent/terminal-history"}, {[]string{"create", "task-1", "--name", "Cross check", "--agent", "opencode-v2", "--model", "local/deepseek", "--effort", "max", "--mode", "chat", "--permissions", "bypass-permissions", "--prompt", "Review races"}, "POST", "/api/v1/sessions"}, {[]string{"lock", "extra-2"}, "PATCH", "/api/v1/sessions/extra-2/task-agent"}, {[]string{"unlock", "extra-2"}, "PATCH", "/api/v1/sessions/extra-2/task-agent"}, {[]string{"archive", "extra-2"}, "PATCH", "/api/v1/sessions/extra-2/task-agent"}, {[]string{"restore", "extra-2"}, "PATCH", "/api/v1/sessions/extra-2/task-agent"}, {[]string{"rename", "extra-2", "Second review"}, "PATCH", "/api/v1/sessions/extra-2/task-agent"}} {
		t.Run(strings.Join(tc.args[:2], "/"), func(t *testing.T) {
			cfg := setConfigEnv(t)
			srv, capture := paneServer(t, 200, `{"session":{"id":"extra-2"}}`)
			writeRunFileFor(t, cfg, srv)
			out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, append([]string{"task-agent"}, tc.args...)...)
			if err != nil {
				t.Fatal(err)
			}
			if capture.method != tc.method || capture.path != tc.path || !strings.Contains(out, "extra-2") {
				t.Fatalf("request %s %s; output %s", capture.method, capture.path, out)
			}
			if tc.args[0] == "create" {
				var request map[string]any
				if err := json.Unmarshal([]byte(capture.body), &request); err != nil {
					t.Fatal(err)
				}
				for key, want := range map[string]string{"taskParentId": "task-1", "displayName": "Cross check", "harness": "opencode-v2", "model": "local/deepseek", "effort": "max", "mode": "chat", "approvalMode": "bypass-permissions", "prompt": "Review races"} {
					if request[key] != want {
						t.Fatalf("%s=%v; want %s", key, request[key], want)
					}
				}
			}
		})
	}
}
func TestTaskAgentCLIUsageAndDaemonErrors(t *testing.T) {
	for _, args := range [][]string{{"list"}, {"lock"}, {"create", "task-1"}, {"create", "task-1", "--name", "Check", "--mode", "wrong"}} {
		_, _, err := executeCLI(t, Deps{}, append([]string{"task-agent"}, args...)...)
		var usage usageError
		if !errors.As(err, &usage) {
			t.Fatalf("%v: expected usage error, got %v", args, err)
		}
	}
	cfg := setConfigEnv(t)
	srv, _ := paneServer(t, http.StatusConflict, `{"kind":"conflict","code":"TASK_AGENT_READ_ONLY","message":"Unlock first","requestId":"task-agent-request"}`)
	writeRunFileFor(t, cfg, srv)
	_, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "task-agent", "unlock", "extra-2")
	if err == nil || (!strings.Contains(err.Error(), "Unlock first") || !strings.Contains(err.Error(), "task-agent-request")) {
		t.Fatalf("daemon error lost: %v", err)
	}
}

func TestTaskAgentMemoryFlags(t *testing.T) {
	for _, choice := range []string{"", "true", "false"} {
		for _, notify := range []string{"none", "on-completion"} {
			t.Run(choice+notify, func(t *testing.T) {
				cfg := setConfigEnv(t)
				t.Setenv("AO_SESSION_ID", "caller")
				var got *bool
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch r.URL.Path {
					case "/api/v1/sessions/parent":
						_, _ = io.WriteString(w, `{"session":{"id":"parent","projectId":"project"}}`)
					case "/api/v1/sessions", "/api/v1/work-requests":
						var req spawnRequest
						if notify == "on-completion" {
							var work workAPIRequest
							if err := json.NewDecoder(r.Body).Decode(&work); err != nil {
								t.Error(err)
							}
							if err := json.Unmarshal(work.Spawn, &req); err != nil {
								t.Error(err)
							}
						} else {
							if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
								t.Error(err)
							}
						}
						got = req.UseMemories
						if notify == "on-completion" {
							_, _ = io.WriteString(w, `{"request":{"id":"create-memory","targetSessionId":"extra","phase":"running"}}`)
						} else {
							_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
						}
					case "/api/v1/sessions/extra":
						_, _ = io.WriteString(w, `{"session":{"id":"extra","status":"idle"}}`)
					default:
						t.Errorf("unexpected route %s", r.URL.Path)
					}
				}))
				defer srv.Close()
				writeRunFileFor(t, cfg, srv)
				args := []string{"task-agent", "create", "parent", "--name", "Helper", "--prompt", "Inspect", "--notify", notify}
				if choice != "" {
					args = append(args, "--use-memories="+choice)
				}
				if notify == "on-completion" {
					args = append(args, "--request-id", "create-memory")
				}
				if _, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...); err != nil {
					t.Fatal(err)
				}
				if choice == "" {
					if got != nil {
						t.Fatal("omission lost")
					}
				} else if got == nil || *got != (choice == "true") {
					t.Fatalf("choice %s lost: %v", choice, got)
				}
			})
		}
	}
}

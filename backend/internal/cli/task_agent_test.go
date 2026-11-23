package cli

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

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

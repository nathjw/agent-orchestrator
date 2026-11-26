package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMCPWorkQueueLaunchPreservesCallerAndDaemonFences(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "saved-orchestrator")
	fail := false
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/work-queue/items/wq-saved/launch" {
			t.Errorf("unexpected daemon request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["callerSessionId"] != "saved-orchestrator" || body["attempt"] != "exact-attempt" || len(body) != 2 {
			t.Error("MCP changed the daemon launch boundary", body)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if fail {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"kind":"conflict","code":"WORK_QUEUE_LAUNCH_FENCED","message":"This startup is no longer active","requestId":"mcp-queue-test"}`)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"item":{"id":"wq-saved","leadSessionId":"lead","state":"in_progress"}}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	call := mcpCall("work_queue_launch", map[string]any{"itemId": "wq-saved", "attempt": "exact-attempt"})
	result := runMCP(t, call)[0]
	if result.Error != nil || result.Result.IsError || len(result.Result.Content) != 1 || !strings.Contains(result.Result.Content[0].Text, `"leadSessionId":"lead"`) {
		t.Fatal("MCP launch failed", result)
	}
	fail = true
	result = runMCP(t, call)[0]
	if !result.Result.IsError || !strings.Contains(result.Result.Content[0].Text, "WORK_QUEUE_LAUNCH_FENCED") || !strings.Contains(result.Result.Content[0].Text, "mcp-queue-test") || calls != 2 {
		t.Fatal("MCP lost the daemon error envelope", result, calls)
	}
}

func TestMCPWorkQueueLaunchRejectsInvalidOrCallerSuppliedSettings(t *testing.T) {
	setConfigEnv(t)
	for _, tc := range []struct {
		name, caller string
		args         map[string]any
	}{
		{"missing caller", "", map[string]any{"itemId": "item", "attempt": "token"}},
		{"missing item", "caller", map[string]any{"attempt": "token"}},
		{"missing attempt", "caller", map[string]any{"itemId": "item"}},
		{"forged caller", "caller", map[string]any{"itemId": "item", "attempt": "token", "callerSessionId": "other"}},
		{"rewritten prompt", "caller", map[string]any{"itemId": "item", "attempt": "token", "prompt": "different work"}},
		{"oversize item", "caller", map[string]any{"itemId": strings.Repeat("x", 129), "attempt": "token"}},
		{"oversize attempt", "caller", map[string]any{"itemId": "item", "attempt": strings.Repeat("x", 129)}},
		{"wrong type", "caller", map[string]any{"itemId": "item", "attempt": 5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AO_SESSION_ID", tc.caller)
			result := runMCP(t, mcpCall("work_queue_launch", tc.args))[0]
			if result.Error != nil || !result.Result.IsError || strings.Contains(result.Result.Content[0].Text, "daemon is not running") {
				t.Fatal("invalid tool input reached the daemon", result)
			}
		})
	}
}

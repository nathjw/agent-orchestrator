package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
)

func TestQueueToolsInspectReadAndMessageThroughScopedDaemonAPI(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "orchestrator")
	files, messages, claims := 0, 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get(caller.Header) != "orchestrator" {
			t.Error("lost attributed caller")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/work-queue/items/item/inspect":
			if r.Method != http.MethodGet {
				t.Error("inspection mutated state")
			}
			_, _ = io.WriteString(w, `{"item":{"id":"item","state":"in_progress","orchestratorId":"orchestrator","leadSessionId":"lead"},"queue":{"running":true},"workflow":"Saved PR workflow","lead":{"id":"lead","artifactFiles":[{"path":"report.md","registered":true}]},"requests":[{"id":"child-request","targetSessionId":"child","artifacts":[{"path":"child.md"}]}]}`)
		case "/api/v1/sessions/lead/preview/files/report.md", "/api/v1/sessions/child/preview/files/child.md":
			files++
			if r.URL.Query().Get("source") != "artifact" || r.URL.Query().Get("raw") != "true" || r.Method != http.MethodGet {
				t.Error("lost confined raw-file boundary")
			}
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = io.WriteString(w, "# Report\nReady to publish.\n")
		case "/api/v1/work-queue/items/item/message":
			messages++
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if len(body) != 3 || body["requestId"] != "fix-1" || body["delivery"] != "steer" || body["message"] != "Open the PR" {
				t.Error("tool supplied extra authority", body)
			}
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"request":{"id":"saved-followup","targetSessionId":"lead"}}`)
		case "/api/v1/sessions/lead/pr/claim":
			claims++
			var body struct {
				PR            string `json:"pr"`
				AllowTakeover *bool  `json:"allowTakeover"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body.PR != "42" || body.AllowTakeover == nil || *body.AllowTakeover {
				t.Error("unsafe PR ownership request", body)
			}
			_, _ = io.WriteString(w, `{"ok":true,"sessionId":"lead"}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	writeRunFileFor(t, cfg, server)
	for _, call := range []string{
		mcpCall("work_queue_inspect", map[string]any{"itemId": "item"}),
		mcpCall("work_queue_read_artifact", map[string]any{"itemId": "item", "sessionId": "lead", "path": "report.md"}),
		mcpCall("work_queue_read_artifact", map[string]any{"itemId": "item", "sessionId": "child", "path": "child.md"}),
		mcpCall("work_queue_message", map[string]any{"itemId": "item", "requestId": "fix-1", "delivery": "steer", "message": "Open the PR"}),
		mcpCall("work_queue_claim_pr", map[string]any{"itemId": "item", "pr": "42"}),
	} {
		if result := runMCP(t, call)[0]; result.Error != nil || result.Result.IsError {
			t.Fatal(result)
		}
	}
	if files != 2 || messages != 1 || claims != 1 {
		t.Fatal("lost scoped operations", files, messages, claims)
	}
	for _, args := range []map[string]any{
		{"itemId": "item", "sessionId": "unrelated", "path": "report.md"},
		{"itemId": "item", "sessionId": "lead", "path": "../secret"},
		{"itemId": "item", "sessionId": "lead", "path": "unregistered.md"},
	} {
		if result := runMCP(t, mcpCall("work_queue_read_artifact", args))[0]; !result.Result.IsError {
			t.Fatal("unrelated artifact accepted", result)
		}
	}
	if files != 2 {
		t.Fatal("forbidden artifact reached filesystem boundary", files)
	}
}

func TestQueueSupervisionToolsRejectForgedSettingsAndInvalidChoices(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "orchestrator")
	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"work_queue_inspect", map[string]any{"itemId": "item", "callerSessionId": "other"}},
		{"work_queue_claim_pr", map[string]any{"itemId": "item", "pr": "42", "allowTakeover": true}},
		{"work_queue_message", map[string]any{"itemId": "item", "requestId": "fix", "message": "continue", "delivery": "steer", "targetSessionId": "other"}},
		{"work_queue_message", map[string]any{"itemId": "item", "requestId": "fix", "message": "continue", "delivery": "steer", "permissions": "bypass-permissions"}},
		{"work_queue_message", map[string]any{"itemId": "item", "message": "continue", "delivery": "steer"}},
		{"work_queue_message", map[string]any{"itemId": "item", "requestId": "fix", "message": strings.Repeat("x", 2049), "delivery": "queue"}},
		{"work_queue_message", map[string]any{"itemId": "item", "requestId": "fix", "message": "continue", "delivery": "force"}},
	} {
		result := runMCP(t, mcpCall(tc.tool, tc.args))[0]
		if result.Error != nil || !result.Result.IsError || strings.Contains(result.Result.Content[0].Text, "daemon is not running") {
			t.Fatal("invalid tool reached daemon", tc, result)
		}
	}
	for _, args := range [][]string{{"work-queue", "inspect", "item"}, {"work-queue", "message", "item", "--message", "continue"}} {
		t.Setenv("AO_SESSION_ID", "")
		if _, _, err := executeCLI(t, Deps{}, args...); ExitCode(err) != 2 {
			t.Fatal("missing caller did not fail as usage", args, err)
		}
	}
}

func TestQueueMessageToolKeepsDaemonHeldEnvelope(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "orchestrator")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"kind":"conflict","code":"WORK_QUEUE_HELD","message":"Queue stopped","requestId":"scope-check"}`)
	}))
	t.Cleanup(server.Close)
	writeRunFileFor(t, cfg, server)
	result := runMCP(t, mcpCall("work_queue_message", map[string]any{"itemId": "item", "requestId": "fix", "message": "continue", "delivery": "queue"}))[0]
	if !result.Result.IsError || !strings.Contains(result.Result.Content[0].Text, "WORK_QUEUE_HELD") || !strings.Contains(result.Result.Content[0].Text, "scope-check") {
		t.Fatal("held/error attribution lost", result)
	}
}

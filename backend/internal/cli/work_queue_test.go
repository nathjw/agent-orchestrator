package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkQueueLaunchRequiresSavedAttemptAndCaller(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "")
	for _, args := range [][]string{{"work-queue", "launch"}, {"work-queue", "launch", "item", "--attempt", "token"}, {"work-queue", "list"}} {
		_, _, err := executeCLI(t, Deps{}, args...)
		if ExitCode(err) != 2 {
			t.Fatalf("%v: %v", args, err)
		}
	}
	t.Setenv("AO_SESSION_ID", "caller")
	_, _, err := executeCLI(t, Deps{}, "work-queue", "launch", "item")
	if ExitCode(err) != 2 {
		t.Fatal(err)
	}
}
func TestWorkQueueLaunchUsesDaemonAndPreservesErrors(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "caller")
	fail := false
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/api/v1/work-queue/items/wq-item/launch" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["attempt"] != "exact-token" || body["callerSessionId"] != "caller" || len(body) != 2 {
			t.Error("lost daemon-owned launch boundary", body)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if fail {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"kind":"conflict","code":"WORK_QUEUE_LAUNCH_FENCED","message":"This startup is no longer active","requestId":"queue-test"}`)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"item":{"id":"wq-item","leadSessionId":"lead","state":"in_progress"}}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work-queue", "launch", "wq-item", "--attempt", "exact-token")
	if err != nil || !strings.Contains(out, `"leadSessionId": "lead"`) {
		t.Fatal(out, err)
	}
	fail = true
	_, _, err = executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work-queue", "launch", "wq-item", "--attempt", "exact-token")
	if err == nil || !strings.Contains(err.Error(), "WORK_QUEUE_LAUNCH_FENCED") || !strings.Contains(err.Error(), "queue-test") || calls != 2 {
		t.Fatal("lost envelope", err, calls)
	}
}
func TestAgentPresetUsesQueueSnapshotInInvokingProject(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "lead")
	t.Setenv("AO_PROJECT_ID", "p")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/api/v1/sessions/lead/work-queue-presets" {
			t.Errorf("queue lookup fell through to mutable defaults %s", r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"found":true,"agents":[{"name":"Saved Deepseek","harness":"opencode-v2","agentConfig":{"model":"local/deepseek","effort":"max","permissions":"bypass-permissions"}}]}`)
	}))
	t.Cleanup(srv.Close)
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "agent-preset", "list")
	if err != nil || !strings.Contains(out, `"source": "work-queue"`) || !strings.Contains(out, "Saved Deepseek") {
		t.Fatal(out, err)
	}
}

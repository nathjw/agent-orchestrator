package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkPauseCommandsUseScopedDaemonProtocol(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "caller")
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/telemetry/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		paths = append(paths, r.Method+" "+r.URL.Path)
		if r.Method == http.MethodPost {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["callerSessionId"] != "caller" {
				t.Error("actor missing", body)
			}
			if r.URL.Path == "/api/v1/work-pauses" && (body["id"] != "checkpoint-1" || body["checkpoint"] != "Before publication" || body["reason"] != "Wait for decision" || body["targetSessionId"] != "lead") {
				t.Error(body)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"pause":{"id":"checkpoint-1","state":"requested"}}`))
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	for _, args := range [][]string{
		{"request", "--session", "lead", "--checkpoint", "Before publication", "--reason", "Wait for decision", "--request-id", "checkpoint-1"},
		{"get", "checkpoint-1"}, {"ack", "checkpoint-1"}, {"resume", "checkpoint-1", "--message", "Continue"}, {"cancel", "checkpoint-1"},
	} {
		if _, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, append([]string{"work", "pause"}, args...)...); err != nil {
			t.Fatal(args, err)
		}
	}
	if len(paths) != 5 || paths[0] != "POST /api/v1/work-pauses" || paths[1] != "GET /api/v1/work-pauses/checkpoint-1" || paths[2] != "POST /api/v1/work-pauses/checkpoint-1/ack" {
		t.Fatal(paths)
	}
	for _, args := range [][]string{{"request", "--session", "lead"}, {"ack"}, {"resume", "bad/id"}, {"cancel", "checkpoint-1", "--message", "stray"}} {
		if _, _, err := executeCLI(t, Deps{}, append([]string{"work", "pause"}, args...)...); err == nil {
			t.Fatal("invalid invocation accepted", args)
		}
	}
	if len(paths) != 5 {
		t.Fatal("invalid usage contacted daemon", paths)
	}
}

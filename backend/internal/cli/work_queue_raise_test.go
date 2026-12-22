package cli

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
)

func TestWorkQueueRaiseValidation(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "agent")
	t.Setenv("AO_PROJECT_ID", "p")
	t.Setenv("AO_SHELL_TERMINAL", "")
	for _, args := range [][]string{
		{"--description", "Proposal"},
		{"--request-id", "proposal", "--description", "Proposal", "--depends-on", ""},
		{"--request-id", "proposal", "--description", "Proposal", "--depends-on", "wq-proposal"},
		{"--request-id", "proposal", "--description", "Proposal", "--depends-on", "wq-a", "--depends-on", "wq-a"},
		{"--request-id", "proposal"},
		{"--request-id", "proposal", "--description", "Proposal", "--category", "arbitrary"},
		{"--request-id", "proposal", "--description", "Proposal", "--auto-merge"},
		{"--request-id", "proposal", "--description", "Proposal", "--draft=false"},
		{"--request-id", "proposal", "--description", "Proposal", "--description-file", "/unused"},
	} {
		_, _, err := executeCLI(t, Deps{}, append([]string{"work-queue", "raise", "--title", "Proposal"}, args...)...)
		if ExitCode(err) != 2 {
			t.Fatal(args, err)
		}
	}
	t.Setenv("AO_SESSION_ID", "")
	_, _, err := executeCLI(t, Deps{}, "work-queue", "raise", "--request-id", "proposal", "--description", "Proposal")
	if ExitCode(err) != 2 {
		t.Fatal("missing caller accepted", err)
	}
}

func TestWorkQueueRaiseUploadsAllowedFieldsAndPreservesErrors(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "agent")
	t.Setenv("AO_PROJECT_ID", "p")
	t.Setenv("AO_SHELL_TERMINAL", "")
	dir := t.TempDir()
	description := filepath.Join(dir, "brief.md")
	file := filepath.Join(dir, "evidence.txt")
	if err := os.WriteFile(description, []byte("Repair reconnect"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("Evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/telemetry/cli-invoked" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/projects/p/work-queue/raise" || r.Header.Get(caller.Header) != "agent" {
			t.Error("wrong route or attribution", r.Method, r.URL.Path, r.Header.Get(caller.Header))
		}
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 7 || string(body["dependencyIds"]) != `["wq-a","wq-b"]` {
			t.Error("unexpected settings", body)
		}
		var in queueAgentDraft
		data, _ := json.Marshal(body)
		if err := json.Unmarshal(data, &in); err != nil {
			t.Error(err)
		}
		if in.Title != "Reconnect" || in.Description != "Repair reconnect" || in.ClientRequestID != "proposal" || in.LaneID != "main" || in.Category != "bug" || len(in.Attachments) != 1 || in.Attachments[0].Data != base64.StdEncoding.EncodeToString([]byte("Evidence")) || in.Attachments[0].MimeType != "text/plain" {
			t.Error(in)
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		if calls > 1 {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"kind":"forbidden","code":"WORK_QUEUE_AGENT_REQUIRED","message":"Agent is stopped","requestId":"raise-test"}`)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"item":{"id":"wq-proposal","draft":true,"raisedByAgent":{"sessionId":"agent","name":"Agent"}}}`)
	}))
	t.Cleanup(server.Close)
	writeRunFileFor(t, cfg, server)
	args := []string{"work-queue", "raise", "--request-id", "proposal", "--title", "Reconnect", "--description-file", description, "--category", "bug", "--lane", "main", "--attach", file, "--depends-on", "wq-a", "--depends-on", "wq-b"}
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if err != nil || !strings.Contains(out, `"draft": true`) || !strings.Contains(out, `"raisedByAgent"`) {
		t.Fatal(out, err)
	}
	_, _, err = executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if err == nil || !strings.Contains(err.Error(), "WORK_QUEUE_AGENT_REQUIRED") || !strings.Contains(err.Error(), "raise-test") {
		t.Fatal("lost error envelope", err)
	}
}

func TestWorkQueueRaiseBlankTitleDefersToDaemon(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		code     string
		wantExit int
	}{
		{"saved untitled retry", http.StatusCreated, "", 0},
		{"new blank title", http.StatusBadRequest, "INVALID_WORK_QUEUE", 2},
		{"changed retry", http.StatusConflict, "WORK_QUEUE_CHANGED", 1},
		{"forbidden", http.StatusForbidden, "WORK_QUEUE_AGENT_REQUIRED", 1},
		{"other bad request", http.StatusBadRequest, "INVALID_JSON", 1},
		{"server failure", http.StatusInternalServerError, "INVALID_WORK_QUEUE", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := setConfigEnv(t)
			t.Setenv("AO_SESSION_ID", "agent")
			t.Setenv("AO_PROJECT_ID", "p")
			t.Setenv("AO_SHELL_TERMINAL", "")
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1/projects/p/work-queue/raise" || r.Header.Get(caller.Header) != "agent" {
					t.Errorf("wrong route or attribution: %s %s", r.Method, r.URL.Path)
				}
				var body map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				if calls < 2 {
					if _, ok := body["title"]; ok {
						t.Error("empty title must remain omitted for exact retries")
					}
				} else if string(body["title"]) != `"   "` {
					t.Errorf("whitespace title rewritten: %s", body["title"])
				}
				if string(body["clientRequestId"]) != `"proposal"` || string(body["description"]) != `"Proposal"` {
					t.Errorf("retry intent changed: %v", body)
				}
				calls++
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				if tc.wantExit == 0 {
					_, _ = io.WriteString(w, `{"item":{"id":"wq-proposal","title":"","draft":true}}`)
				} else {
					_ = json.NewEncoder(w).Encode(map[string]string{"code": tc.code, "message": "enter a work item title", "requestId": "raise-title-test"})
				}
			}))
			defer server.Close()
			writeRunFileFor(t, cfg, server)
			for _, titleArgs := range [][]string{nil, {"--title", ""}, {"--title", "   "}} {
				args := append([]string{"work-queue", "raise", "--request-id", "proposal", "--description", "Proposal"}, titleArgs...)
				out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
				if ExitCode(err) != tc.wantExit {
					t.Fatalf("exit = %d, want %d: %v", ExitCode(err), tc.wantExit, err)
				}
				if tc.wantExit == 0 {
					if !strings.Contains(out, `"id": "wq-proposal"`) {
						t.Fatalf("saved retry response lost: %s", out)
					}
				} else if err == nil || !strings.Contains(err.Error(), tc.code) || !strings.Contains(err.Error(), "raise-title-test") {
					t.Fatalf("daemon error envelope lost: %v", err)
				}
			}
			if calls != 3 {
				t.Fatalf("daemon calls = %d, want 3", calls)
			}
		})
	}
}

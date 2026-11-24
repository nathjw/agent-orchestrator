package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendProgressUsesNoticeRouteInsteadOfAgentInput(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "lead")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/telemetry/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		calls++
		if r.URL.Path != "/api/v1/work-progress" || r.Method != http.MethodPost {
			t.Errorf("progress reached execution route %s %s", r.Method, r.URL.Path)
		}
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if input["senderSessionId"] != "lead" || input["targetSessionId"] != "parent" || input["message"] != "Useful progress" || input["id"] == "" {
			t.Error(input)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"activityId":"notice","wakesAgent":false}`))
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "send", "--session", "parent", "--progress", "--message", "Useful progress", "--notify", "none")
	if err != nil || calls != 1 || !strings.Contains(out, "without waking") {
		t.Fatal(out, err, calls)
	}
	for _, args := range [][]string{
		{"--notify", "on-completion"}, {"--notify", "none", "--steer"}, {"--notify", "none", "--client-message-id", "id"},
	} {
		base := []string{"send", "--session", "parent", "--message", "Progress", "--progress"}
		if _, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, append(base, args...)...); err == nil {
			t.Fatal("invalid flags reached API", args)
		}
	}
	if calls != 1 {
		t.Fatal("invalid progress flags contacted daemon", calls)
	}
}

func TestWorkResultReadsExactRequestWithoutSessionHistory(t *testing.T) {
	cfg := setConfigEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/telemetry/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if r.URL.Path != "/api/v1/work-requests/request-1/result" || r.Method != http.MethodGet {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":"Exact final response","source":"chat_turn","truncated":false,"request":{"id":"request-1","artifacts":[{"path":"report.md","href":"ao://sessions/p/s/artifacts/report.md"}]}}`))
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work", "result", "request-1")
	if err != nil || !strings.Contains(out, "Exact final response") || !strings.Contains(out, "report.md") {
		t.Fatal(out, err)
	}
}

func TestWorkJoinDeclaresMembersAndPreservesExplicitRecipient(t *testing.T) {
	cfg := setConfigEnv(t)
	t.Setenv("AO_SESSION_ID", "lead")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/telemetry/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if r.URL.Path != "/api/v1/work-joins" {
			t.Errorf("unexpected route %s", r.URL.Path)
		}
		var input struct {
			RequestID string   `json:"requestId"`
			Lead      string   `json:"leadSessionId"`
			ReportTo  string   `json:"reportTo"`
			Requests  []string `json:"requests"`
			Policy    string   `json:"notificationPolicy"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if input.RequestID != "join-1" || input.Lead != "lead" || input.ReportTo != "parent" || len(input.Requests) != 2 || input.Policy != "on-completion" {
			t.Error(input)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"request":{"id":"join-1","phase":"pending","targetSessionId":"lead"}}`))
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work", "join", "--request", "a", "--request", "b", "--message", "Synthesize", "--report-to", "parent", "--request-id", "join-1", "--notify", "on-completion")
	if err != nil || !strings.Contains(out, "Registered") {
		t.Fatal(out, err)
	}
}

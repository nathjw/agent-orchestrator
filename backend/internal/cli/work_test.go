package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

func TestWorkNotificationPolicyValidatedBeforeDaemonIO(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "caller-one")
	for _, args := range [][]string{
		{"send", "--session", "worker-one", "--message", "review", "--notify", "sometimes"},
		{"spawn", "--name", "review", "--notify", "on-completion"},
		{"task-agent", "create", "task-one", "--name", "review", "--notify", "on-completion"},
	} {
		_, _, err := executeCLI(t, Deps{}, args...)
		if ExitCode(err) != 2 {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if localprofile.Enabled {
		for _, args := range [][]string{
			{"send", "--session", "worker-one", "--message", "review"},
			{"spawn", "--name", "review", "--preset", "Deepseek", "--prompt", "Review"},
			{"task-agent", "create", "task-one", "--name", "review", "--preset", "Claude", "--prompt", "Review"},
		} {
			_, _, err := executeCLI(t, Deps{}, args...)
			if ExitCode(err) != 2 || !strings.Contains(err.Error(), "--notify") {
				t.Fatalf("%v: %v", args, err)
			}
		}
	}
}

func TestTrackedSendUsesDurableRequestAndPreservesErrorEnvelope(t *testing.T) {
	t.Setenv("AO_SESSION_ID", "caller-one")
	cfg := setConfigEnv(t)
	var received workAPIRequest
	status := http.StatusAccepted
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/internal/") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/api/v1/work-requests" || r.Method != http.MethodPost {
			t.Errorf("unexpected route %s", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusAccepted {
			_, _ = io.WriteString(w, `{"code":"WORK_ACCEPTED_PENDING","message":"recovering","requestId":"http-request-one","details":{"workRequestId":"review-one"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"request":{"id":"review-one","phase":"running","targetSessionId":"worker-one"}}`)
	}))
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	args := []string{"send", "--session", "worker-one", "--message", "review", "--notify", "on-completion", "--request-id", "review-one"}
	out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if err != nil {
		t.Fatal(err)
	}
	if received.RequestID != "review-one" || received.CallerSessionID != "caller-one" || received.Message != "[from caller-one] review" || received.Operation != "send" || !strings.Contains(out, "ao work get review-one") {
		t.Fatal(fmt.Sprint(received), out)
	}
	status = http.StatusServiceUnavailable
	_, _, err = executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, args...)
	if err == nil || !strings.Contains(err.Error(), "WORK_ACCEPTED_PENDING") || !strings.Contains(err.Error(), "--request-id review-one") {
		t.Fatal(err)
	}
}

package cli

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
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

func TestWorkGetBlockedDelivery(t *testing.T) {
	cfg := setConfigEnv(t)
	dir := t.TempDir()
	st := sqlitetest.MustOpenAt(t, dir)
	now := time.Now().UTC()
	require.NoError(t, st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "demo", Path: dir, RegisteredAt: now}))
	actor, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "demo", Kind: domain.KindWorker, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	db, err := sql.Open("sqlite", filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer db.Close()
	_, err = db.Exec(`INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,phase,target_session_id,target_mode,dispatch_started_at,created_at,updated_at,blocked_reason) VALUES
 ('held','secret',?,'send','{}','dispatching',?,'tui',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'Obsolete workflow agents'),
 ('join','secret',?,'send','{"afterRequests":["held"]}','pending',?,'chat',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'')`, actor.ID, actor.ID, actor.ID, actor.ID)
	require.NoError(t, err)
	r := chi.NewRouter()
	r.Route("/api/v1", (&controllers.CoordinationController{Svc: coordination.New(coordination.Deps{Store: st})}).Register)
	srv := httptest.NewServer(r)
	defer srv.Close()
	writeRunFileFor(t, cfg, srv)
	for _, id := range []string{"held", "join"} {
		out, _, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, "work", "get", id)
		require.NoError(t, err)
		require.NotContains(t, out, "secret")
		var result controllers.CoordinationWorkResponse
		require.NoError(t, json.Unmarshal([]byte(out), &result))
		if id == "held" {
			require.Equal(t, actor.ID, result.Request.TargetSessionID)
			require.Equal(t, "dispatching", result.Request.Phase)
			require.NotNil(t, result.Request.DispatchStartedAt)
			require.Contains(t, result.Request.BlockedReason, "Obsolete")
		} else {
			require.Len(t, result.Request.Dependencies, 1)
			require.Contains(t, result.Request.Dependencies[0].BlockedReason, "Obsolete")
		}
	}
}

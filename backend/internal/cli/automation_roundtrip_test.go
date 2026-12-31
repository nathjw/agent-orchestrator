package cli

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

// Exercise the original CLI DTOs against the current controller and SQLite.
func TestAutomationLegacyCLIRoundTrip(t *testing.T) {
	cfg := setConfigEnv(t)
	st := sqlitetest.MustOpen(t)
	now := time.Date(2026, 3, 6, 8, 0, 0, 0, time.UTC)
	require.NoError(t, st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "demo", Path: t.TempDir(), RegisteredAt: now}))
	svc := automation.New(automation.Deps{Store: st, Clock: func() time.Time { return now }})
	r := chi.NewRouter()
	r.Route("/api/v1", (&controllers.AutomationsController{Svc: svc}).Register)
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	writeRunFileFor(t, cfg, server)
	run := func(args ...string) automationDTO {
		t.Helper()
		out, stderr, err := executeCLI(t, Deps{ProcessAlive: func(int) bool { return true }}, append(append([]string{"automation"}, args...), "--json")...)
		require.NoError(t, err, stderr)
		var result automationEnvelopeDTO
		require.NoError(t, json.Unmarshal([]byte(out), &result))
		return result.Automation
	}
	a := run("create", "--project", "demo", "--kind", "orchestrator", "--name", "Review", "--prompt", "Summarize", "--timezone", "Asia/Calcutta", "--rrule", "FREQ=MINUTELY;INTERVAL=13")
	require.Contains(t, a.RRule, "DTSTART;TZID=Asia/Calcutta:")
	require.Contains(t, a.RRule, "INTERVAL=13")
	now = now.Add(4 * time.Minute)
	edited := run("update", a.ID, "--name", "Renamed")
	got := run("get", a.ID)
	require.Equal(t, edited, got)
	require.Equal(t, "Renamed", got.DisplayName)
	require.Equal(t, "orchestrator", got.Kind)
	require.Equal(t, a.ID, got.ID)
	require.Equal(t, a.RRule, got.RRule)
	require.Equal(t, a.NextRunAt, got.NextRunAt)
}

package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestAutomationProviderHistoryRetention(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st := sqlitetest.MustOpenAt(t, dir)
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "ao.db"))
	require.NoError(t, err)
	defer db.Close()
	src := domain.EventSource{ID: "fixture", Scope: "team"}
	_, err = db.ExecContext(ctx, "INSERT INTO automation_sources(stream) VALUES(?)", src.Stream())
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<10000)
	INSERT INTO automation_events(stream,identity,payload) SELECT ?,i,json_object('occurredAt','2026-01-01T00:00:00Z') FROM n`, src.Stream())
	require.NoError(t, err)
	count := func(want int) {
		var n int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM automation_events WHERE stream=?", src.Stream()).Scan(&n))
		require.Equal(t, want, n)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	page := domain.EventPage{NextCursor: "new", RetainSince: at, Events: []domain.SourceEvent{{ID: "late", OccurredAt: at}}}
	require.NoError(t, st.CommitAutomationPage(ctx, src, domain.SourcePosition{Generation: 1}, page, "", at))
	health, err := st.AutomationSourceHealth(ctx, src.Stream())
	require.NoError(t, err)
	require.True(t, health.ResyncRequired)
	require.EqualValues(t, 1, health.Gaps)
	count(10001)
	require.NoError(t, st.ResyncAutomationSource(ctx, src.Stream(), 1))
	count(10000)
	page.RetainSince = at.Add(time.Hour)
	page.Events[0].ID = "fresh"
	page.Events[0].OccurredAt = page.RetainSince
	require.NoError(t, st.CommitAutomationPage(ctx, src, domain.SourcePosition{Generation: 3}, page, "", page.RetainSince))
	health, err = st.AutomationSourceHealth(ctx, src.Stream())
	require.NoError(t, err)
	require.False(t, health.ResyncRequired)
	count(10000)
}

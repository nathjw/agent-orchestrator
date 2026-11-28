package sqlite

import (
	"database/sql"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTelemetryPurgePreservesSessions(t *testing.T) {
	db, err := sql.Open("sqlite", databaseURI(t.TempDir())+pragmas)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	func() {
		gooseMu.Lock()
		defer gooseMu.Unlock()
		goose.SetBaseFS(migrationsFS)
		goose.SetLogger(goose.NopLogger())
		if err := goose.SetDialect("sqlite3"); err != nil {
			t.Fatal(err)
		}
		if err := goose.UpTo(db, "migrations", 20261127230539287); err != nil {
			t.Fatal(err)
		}
	}()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO projects (id, path, registered_at) VALUES ('kept', '/repo', CURRENT_TIMESTAMP)`)
	insertSession := func(id string, num int) {
		t.Helper()
		exec(`INSERT INTO sessions (id, project_id, num, harness, activity_last_at, created_at, updated_at)
   VALUES (?, 'kept', ?, 'codex', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, id, num)
	}
	insertSession("kept-1", 1)
	exec(`INSERT INTO telemetry_event (id, occurred_at, name, source, level, payload_json)
  VALUES ('retired', CURRENT_TIMESTAMP, 'old-event', 'daemon', 'info', '{}')`)
	exec(`INSERT INTO usage_project_identity (project_id, install_id, telemetry_id) VALUES ('kept', 'old-install', 'old-identity')`)
	exec(`INSERT INTO usage_message_summary (session_id, pending_count) VALUES ('kept-1', 10)`)
	exec(`INSERT INTO usage_pr_measurement (pr_key, project_id) VALUES ('old-pr', 'kept')`)
	exec(`INSERT INTO session_telemetry (session_id, created_by, waiting_input_count, end_claimed) VALUES ('kept-1', 'user', 5, 1)`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN (
  'telemetry_event', 'telemetry_lifetime_sessions',
  'usage_project_identity', 'usage_message_summary', 'usage_pr_measurement', 'session_telemetry',
  'telemetry_lifetime_sessions_insert', 'telemetry_lifetime_sessions_promote')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("retired telemetry objects remaining: %d", count)
	}
	insertSession("kept-2", 2)
	exec(`UPDATE sessions SET is_task_preparation = 1 WHERE id = 'kept-2'`)
	exec(`UPDATE sessions SET is_task_preparation = 0 WHERE id = 'kept-2'`)
	if err := db.QueryRow(`SELECT COUNT(*) FROM sessions WHERE project_id = 'kept' AND harness = 'codex'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("retained sessions = %d, want 2", count)
	}
}

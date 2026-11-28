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
	exec(`UPDATE agent_switch_failure_policy SET enabled = 1, consent_generation = 'old-consent', destination_fingerprint = 'old-destination'`)
	exec(`INSERT INTO agent_switch_failure_receipts (dedupe_key, report_kind, durable_state_fingerprint, recorded_at)
  VALUES ('old-receipt', 'old-report', 'old-state', CURRENT_TIMESTAMP)`)
	exec(`INSERT INTO agent_switch_failure_delivery_state (destination_fingerprint, error_not_before)
  VALUES ('old-destination', CURRENT_TIMESTAMP)`)
	exec(`INSERT INTO agent_switch_failure_outbox (
  id, schema_version, envelope_encoding_version, dedupe_key, destination_fingerprint,
  report_kind, scope, failure_point, classifier_callsite, phase, error_code, fault_code,
  execution, execution_attempt_id, mode, from_harness, target_harness, target_start_mode,
  runtime_backend, call_outcome, ownership, compensation, user_impact, source_stop_confirmed,
  target_owner_committed, gate_retained, occurred_at, sanitized_stack, stack_fingerprint,
  canonical_event_json, expires_at, available_at)
  VALUES ('old-event', 1, 1, 'old-dedupe', 'old-destination',
  '', '', '', '', '', '', '', '', '', '', 'codex', 'claude-code', '',
  '', '', '', '', '', '', '', '', CURRENT_TIMESTAMP, X'00', 'old-stack',
  X'7B7D', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name IN (
  'agent_switch_failure_delivery_state', 'agent_switch_failure_outbox',
  'agent_switch_failure_receipts', 'agent_switch_failure_policy', 'idx_agent_switch_failure_outbox_pending',
  'telemetry_event', 'telemetry_lifetime_sessions',
  'usage_project_identity', 'usage_message_summary', 'usage_pr_measurement', 'session_telemetry',
  'telemetry_lifetime_sessions_insert', 'telemetry_lifetime_sessions_promote')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("retired telemetry objects remaining: %d", count)
	}
	if err := migrate(db); err != nil {
		t.Fatalf("repeat startup: %v", err)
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

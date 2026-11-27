package sqlite

import "testing"

func TestWorkQueueNotificationMigrationPreservesHistoryAndDedupe(t *testing.T) {
	testQueueNotificationMigration(t, 20261127060504173, 20261127064558340, "work_queue_start_failed")
}

func TestWorkQueueManualInterventionMigrationPreservesHistoryAndDedupe(t *testing.T) {
	testQueueNotificationMigration(t, 20261127113651794, 20261127161133366, "work_queue_failed")
}

func testQueueNotificationMigration(t *testing.T, previous, next int64, kind string) {
	t.Helper()
	db := openMigratedDatabaseCopy(t, previous)
	const timestamp = "2026-11-27T00:00:00Z"
	if _, err := db.Exec(`
INSERT INTO projects (id, path, registered_at) VALUES ('p', '/fixture', ?);
INSERT INTO sessions (id, num, kind, activity_last_at, created_at, updated_at)
VALUES ('s', 1, 'worker', ?, ?, ?);
INSERT INTO notifications (id, session_id, type, title, status, created_at, source_key, dismissed_at)
VALUES ('existing', 's', 'review_completed', 'Reviewed', 'read', ?, 'review:1', ?);
`, timestamp, timestamp, timestamp, timestamp, timestamp, timestamp); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		upTo(t, db, next)
		if _, err := db.Exec(`INSERT INTO notifications (id, project_id, type, title, created_at, source_key)
VALUES ('failed', 'p', ?, 'Failed', ?, 'startup:1');`, kind, timestamp); err != nil {
			t.Fatal(err)
		}
		var session any
		if err := db.QueryRow(`SELECT session_id FROM notifications WHERE id='failed'`).Scan(&session); err != nil || session != nil {
			t.Fatalf("session=%v err=%v", session, err)
		}
		if _, err := db.Exec(`INSERT INTO notifications (id, project_id, type, title, created_at, source_key)
VALUES ('duplicate', 'p', ?, 'Failed', ?, 'startup:1');`, kind, timestamp); err == nil {
			t.Fatal("duplicate startup fact accepted")
		}
		for _, values := range []string{
			"'invalid', NULL, 'p', 'needs_input', 'legacy-no-session'",
			"'invalid', NULL, NULL, '" + kind + "', 'no-project'",
			"'invalid', NULL, 'p', '" + kind + "', ''",
		} {
			if _, err := db.Exec(`INSERT INTO notifications (id, session_id, project_id, type, source_key, title, created_at)
VALUES (`+values+`, 'Invalid', ?);`, timestamp); err == nil {
				t.Fatalf("invalid notification accepted: %s", values)
			}
		}
		downTo(t, db, previous)
		var key, status, title string
		var dismissed any
		if err := db.QueryRow(`SELECT source_key, status, title, dismissed_at FROM notifications WHERE id='existing'`).Scan(&key, &status, &title, &dismissed); err != nil {
			t.Fatal(err)
		}
		if key != "review:1" || status != "read" || title != "Reviewed" || dismissed == nil {
			t.Fatal("existing notification history changed")
		}
	}
}

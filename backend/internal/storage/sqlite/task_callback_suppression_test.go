package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestCallbackSuppressionMigrationPreservesPendingCheckpointWork(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129050453913); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"checkpoint", "suppressed", "accepted"} {
		forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,created_at,updated_at,wake_state) VALUES(?, 'hash','caller','send','{"pauseId":"pause","pauseStage":"instruction"}','other',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'unavailable')`, id)
	}
	forkExec(t, db, `UPDATE coordination_work_requests SET wake_error='Task archived' WHERE id='suppressed'`)
	forkExec(t, db, `UPDATE coordination_work_requests SET wake_state='accepted' WHERE id='accepted'`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE wake_suppressed=0 AND id IN ('checkpoint','accepted')`, 2)
	forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE wake_suppressed=1 AND id='suppressed' AND wake_state='unavailable'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE phase='pending' AND target_session_id='other'`, 3)
}

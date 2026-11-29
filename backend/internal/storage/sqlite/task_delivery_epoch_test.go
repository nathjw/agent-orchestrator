package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTaskDeliveryEpochMigrationPreservesHistoryAndFencesReopenedWork(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129015345966); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	for i, id := range []string{"initial", "reopened", "completed", "archived"} {
		forkSession(t, db, id, "codex", i+1)
	}
	forkExec(t, db, `UPDATE task_workflows SET epoch=2 WHERE task_id<>'initial'`)
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='completed',completion_reason='accepted' WHERE task_id='completed'`)
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='archived' WHERE task_id='archived'`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id='reopened' AND delivery_after=updated_at AND lifecycle='open'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id<>'reopened' AND delivery_after IS NULL`, 3)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id='completed' AND completion_reason='accepted'`, 1)
}

package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestPlanningResultsMigrationDoesNotInferDelivery(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "existing", "codex", 1)
	if err := goose.UpTo(db, "migrations", 20261207103416409); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `UPDATE sessions SET task_type='planning' WHERE id='existing'`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM planning_results`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id='existing' AND lifecycle='open'`, 1)
	forkExec(t, db, `INSERT INTO planning_results(id,task_id,request_id,request_hash,epoch,summary,references_json,delivered_at) VALUES('result','existing','request','hash',1,'Plan delivered','[]',CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM planning_results WHERE task_id='existing'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='existing' AND event_type='session_updated'`, 1)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM planning_results`, 1)
}

package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestResultPresentationMigrationPreservesDelivery(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261207143306547); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	forkExec(t, db, `INSERT INTO planning_results(id,task_id,request_id,request_hash,epoch,summary,references_json,delivered_at) SELECT 'result',task_id,'request','hash',epoch,'Old delivery','[]',CURRENT_TIMESTAMP FROM task_workflows WHERE task_id='s'`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM planning_results WHERE id='result' AND presentation_only=0 AND turn_id=''`, 1)
	if err := goose.DownTo(db, "migrations", 20261207143306547); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM planning_results WHERE id='result'`, 1)
}

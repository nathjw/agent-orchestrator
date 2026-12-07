package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestReviewTargetMigrationKeepsOwnershipAndDoesNotInferRequests(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "owner", "codex", 1)
	forkSession(t, db, "reviewer", "codex", 2)
	if err := goose.UpTo(db, "migrations", 20261207115023171); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `UPDATE sessions SET task_type='pr_review' WHERE id='reviewer'`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM review_requests`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM review_targets`, 0)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `INSERT INTO review_targets(task_id,project_id,pr_url,provider,host,repo,number,snapshot_json,updated_at) VALUES('reviewer','p','https://github.com/o/r/pull/1','github','github.com','o/r',1,'{}',CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE lifecycle='open'`, 2)
	forkCount(t, db, `SELECT COUNT(*) FROM review_requests`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='owner'`, 0)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM review_targets`, 1)
}

package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkQueueStateNoticeUpgradeAndIntentIdentity(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129080734944); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,running,created_at,updated_at) VALUES('p',TRUE,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_state_notices`, 0)
	forkExec(t, db, `UPDATE project_work_queues SET running=FALSE,generation=generation+1 WHERE project_id='p'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_state_notices WHERE project_id='p' AND running=FALSE AND stage=0 AND published=FALSE`, 1)
	forkExec(t, db, `UPDATE work_queue_state_notices SET request_id='saved',stage=3,published=TRUE WHERE project_id='p'`)
	forkExec(t, db, `UPDATE project_work_queues SET running=FALSE,generation=generation+1,error='diagnostic' WHERE project_id='p'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_state_notices WHERE request_id='saved' AND stage=3 AND published=TRUE`, 1)
	forkExec(t, db, `UPDATE project_work_queues SET running=TRUE,generation=generation+1 WHERE project_id='p'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_state_notices WHERE running=TRUE AND stage=0 AND request_id='' AND published=FALSE`, 1)
}

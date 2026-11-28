package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkQueueLanePauseUpgradePreservesLanesAndEmitsChanges(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Existing lane',1024,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_lanes WHERE id='lane' AND name='Existing lane' AND position=1024 AND paused=FALSE`, 1)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE work_queue_lanes SET paused=TRUE WHERE id='lane'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='p' AND event_type='session_updated' AND json_extract(payload,'$.laneId')='lane' AND json_extract(payload,'$.workQueueChanged')=TRUE`, 1)
}

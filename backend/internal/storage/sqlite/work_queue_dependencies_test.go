package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkQueueDependenciesUpgradeAndChanges(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Existing',1024,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES('a','p','lane',1024,'A','{}','a',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),('b','p','lane',2048,'B','{}','b',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE state='pending'`, 2)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_dependencies`, 0)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `INSERT INTO work_queue_dependencies(item_id,dependency_id) VALUES('a','b')`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='p' AND json_extract(payload,'$.workQueueChanged')=TRUE`, 1)
	forkExec(t, db, `DELETE FROM work_queue_dependencies WHERE item_id='a'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='p' AND json_extract(payload,'$.workQueueChanged')=TRUE`, 2)
}

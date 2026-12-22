package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkQueueParallelismUpgradeDefaultsAndRollback(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Existing',1024,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES('item','p','lane',1024,'Existing brief','{}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_lanes WHERE id='lane' AND max_concurrency=2`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE id='item' AND parallelisable=FALSE`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='queue_unflagged_active_per_lane'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='queue_one_active_per_lane'`, 0)
	if _, err := db.Exec(`UPDATE work_queue_lanes SET max_concurrency=0 WHERE id='lane'`); err == nil {
		t.Fatal("migration accepted lane concurrency below one")
	}
	if _, err := db.Exec(`UPDATE work_queue_items SET parallelisable=TRUE WHERE id='item'`); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE work_queue_lanes SET max_concurrency=7 WHERE id='lane'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='p' AND json_extract(payload,'$.laneId')='lane' AND json_extract(payload,'$.workQueueChanged')=TRUE`, 1)
	// Roll back through queue parallelism even when newer migrations exist.
	if err := goose.DownTo(db, "migrations", 20261222000342654); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('work_queue_lanes') WHERE name='max_concurrency'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('work_queue_items') WHERE name='parallelisable'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='queue_one_active_per_lane'`, 1)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_lanes WHERE id='lane' AND max_concurrency=2`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE id='item' AND parallelisable=FALSE`, 1)
}

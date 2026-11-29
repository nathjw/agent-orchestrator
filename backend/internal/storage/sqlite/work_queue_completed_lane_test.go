package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkQueueCompletedLaneUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Completed',1024,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,state,phase,outcome,created_at,updated_at,completed_at)
 VALUES('done','p','lane',1024,'Retain me','{}','hash','completed','completed','completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `DELETE FROM change_log`)
	// Exercise this migration itself before later migrations are applied.
	if err := goose.UpTo(db, "migrations", 20261129004201021); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_lanes WHERE project_id='p' AND completed=TRUE`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items i JOIN work_queue_lanes l ON l.id=i.lane_id WHERE i.id='done' AND i.original_lane_id='lane' AND i.revision=2 AND l.completed=TRUE AND i.prompt='Retain me'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE json_extract(payload,'$.workQueueChanged')=TRUE AND json_extract(payload,'$.itemId')='done'`, 1)
	forkExec(t, db, `DELETE FROM work_queue_lanes WHERE id='lane'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE id='done'`, 1)
	for _, draft := range []string{"FALSE", "TRUE"} {
		if _, err := db.Exec(`INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,draft,created_at,updated_at)
   SELECT 'bad','p',id,1024,'No','{}','hash',` + draft + `,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP FROM work_queue_lanes WHERE completed=TRUE`); err == nil {
			t.Fatal("system lane accepted pending/draft work")
		}
	}
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('remaining','p','Remaining',1024,CURRENT_TIMESTAMP)`)
	// Downgrading retains history even when its original lane has been removed.
	if err := goose.Down(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE id='done' AND lane_id='remaining'`, 1)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('new','/new',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('new',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_lanes WHERE project_id='new' AND completed=TRUE`, 1)
}

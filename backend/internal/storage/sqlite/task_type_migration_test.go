package sqlite

import "testing"

func TestTaskTypeUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Lane',0,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,created_at,updated_at) VALUES('item','p','lane',0,'Plan something','{}','hash',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE task_type='implementation'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_group_memberships`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM task_group_memberships WHERE joined_by_seed IS NOT NULL OR prior_revision <> 0 OR rolled_back_revision <> 0`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE task_group_id IS NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE json_extract(settings_json,'$.taskType')='implementation'`, 1)
	if _, err := db.Exec(`UPDATE sessions SET task_type='invented' WHERE id='s'`); err == nil {
		t.Fatal("invalid task type persisted")
	}
	forkExec(t, db, `UPDATE sessions SET task_type='planning' WHERE id='s'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE task_type='planning'`, 1)
	forkExec(t, db, `UPDATE sessions SET task_type='implementation' WHERE id='s'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='s' AND event_type='session_updated' AND json_extract(payload,'$.taskType')='implementation'`, 1)
}

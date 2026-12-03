package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTaskCostLimitUpgradePreservesExistingTasks(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,activity_state,activity_last_at,created_at,updated_at) VALUES('task','p',1,'worker','codex','idle',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='task'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_cost_limits`, 0)
	forkExec(t, db, `INSERT INTO task_cost_limits(task_id,max_cost_usd) VALUES('task',10)`)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE task_cost_limits SET reported_cost_usd=10,reached=1,stop_pending=1 WHERE task_id='task'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='task' AND event_type='session_updated'`, 1)
}

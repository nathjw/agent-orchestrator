package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTaskOnHoldUpgradePreservesHistory(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261207153346858); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	forkExec(t, db, `INSERT INTO planning_results(id,task_id,request_id,request_hash,epoch,summary,references_json,delivered_at) SELECT 'result',task_id,'request','hash',epoch,'Saved result','[]',CURRENT_TIMESTAMP FROM task_workflows WHERE task_id='s'`)
	forkExec(t, db, `INSERT INTO task_operations(id,task_id,request_id,request_hash,command,phase,epoch,created_at,updated_at) VALUES('op','s','op-request','hash','complete','succeeded',1,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO task_operation_members(operation_id,session_id,runtime_launch_id,controller_generation,stopped) VALUES('op','s','','',1)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM planning_results WHERE id='result' AND summary='Saved result'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_operation_members WHERE operation_id='op' AND stopped=1`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_operations WHERE command='complete' AND id='op'`, 1)
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='on_hold' WHERE task_id='s'`)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id='s' AND lifecycle='on_hold'`, 1)
	forkSession(t, db, "new", "codex", 2)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id='new' AND lifecycle='open'`, 1)
	if _, err := db.Exec(`UPDATE task_workflows SET lifecycle='invalid' WHERE task_id='s'`); err == nil {
		t.Fatal("accepted invalid lifecycle")
	}
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='open' WHERE task_id='s'`)
	if err := goose.Down(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM task_operation_members WHERE operation_id='op'`, 1)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
}

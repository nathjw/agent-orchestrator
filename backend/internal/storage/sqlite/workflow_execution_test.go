package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkflowExecutionUpgradeAndTriggers(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "existing", "codex", 1)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkSession(t, db, "new", "codex", 2)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_owners WHERE executor='legacy' AND run_id=''`, 2)
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('digest','graph')`)
	if _, err := db.Exec("UPDATE workflow_snapshots SET graph='changed'"); err == nil {
		t.Fatal("snapshot editable")
	}
	const insert = `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
 VALUES(?,'existing',1,'simulation','digest',1,'',0,0,0,'','',X'01')`
	forkExec(t, db, insert, "run")
	if _, err := db.Exec(insert, "second"); err == nil {
		t.Fatal("second owner allowed")
	}
	forkExec(t, db, `UPDATE workflow_runs SET revision=1`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='existing' AND json_extract(payload,'$.workflowRun')='run'`, 1)
	forkExec(t, db, `UPDATE task_workflows SET epoch=epoch+1 WHERE task_id='existing'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_runs WHERE active=1`, 0)
}

func TestLiveWorkflowUpgradeKeepsSimulationReceipts(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "old", "codex", 1)
	if err := goose.UpTo(db, "migrations", 20261222155346722); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO workflow_snapshots VALUES('digest','graph')`)
	forkExec(t, db, `UPDATE workflow_owners SET executor='simulation',run_id='run' WHERE root='old'`)
	forkExec(t, db, `INSERT INTO workflow_runs(id,root,epoch,executor,snapshot,policy,item,cycle,generation,item_revision,contract,checkout,checkpoint)
 VALUES('run','old',1,'simulation','digest',1,'',0,0,0,'','',X'01')`)
	forkExec(t, db, `INSERT INTO workflow_signals VALUES('run','key','ready',1,X'02',0,'receipt')`)
	forkExec(t, db, `INSERT INTO workflow_commands(effect_key,run_id,revision,path,request,request_hash,resource,final,status)
 VALUES('cmd','run',1,'path',X'01','hash','',0,'claimed')`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_signals s JOIN workflow_owners o USING(run_id) WHERE o.executor='simulation' AND s.receipt='receipt'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_queue_blocks`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_reader_receipts`, 0)
	forkExec(t, db, `INSERT INTO workflow_reader_receipts(effect_key,binding,pass,harness,model) VALUES('cmd','digest','','claude-code','model')`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_reader_receipts WHERE reply IS NULL AND cost_usd IS NULL`, 1)
	forkExec(t, db, `INSERT INTO workflow_queue_blocks VALUES('cmd','item',1)`)
	forkExec(t, db, `INSERT INTO workflow_rechecks VALUES('run','request','cmd','digest','daemon-control',1)`)
	forkExec(t, db, `DELETE FROM workflow_commands WHERE effect_key='cmd'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_rechecks`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_reader_receipts`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_queue_blocks`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
}

func TestWorkflowOpeningWithdrawalUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "lead", "codex", 1)
	if err := goose.UpTo(db, "migrations", 20261223011714076); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `UPDATE workflow_owners SET executor='engine',request_id='bound' WHERE root='lead'`)
	forkExec(t, db, `INSERT INTO workflow_chat_openings VALUES('lead',1,'caller',CURRENT_TIMESTAMP)`)
	for _, id := range []string{"other", "bound"} {
		forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,created_at,updated_at) VALUES(?,'hash','caller','spawn','{}','lead',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `UPDATE coordination_work_requests SET phase='finished',completed_at=CURRENT_TIMESTAMP,outcome='cancelled' WHERE id='other'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings WHERE withdrawn=0 AND sender='caller' AND epoch=1`, 1)
	forkExec(t, db, `UPDATE coordination_work_requests SET phase='finished',completed_at=CURRENT_TIMESTAMP,outcome='interrupted' WHERE id='bound'`)
	forkCount(t, db, `SELECT COUNT(*) FROM workflow_chat_openings`, 0)
}

func TestWorkflowCatalogueUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	if err := goose.UpTo(db, "migrations", 20261223025829468); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM workflow_catalogue", 0)
	forkExec(t, db, `INSERT INTO workflow_catalogue VALUES('p','team.first@1',1,1,'source','[]')`)
	if _, err := db.Exec("UPDATE workflow_catalogue SET source='changed'"); err == nil {
		t.Fatal("mutable publication")
	}
}

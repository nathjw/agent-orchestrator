package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestReviewerCostUpgradePreservesNativeOwners(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261203102848705); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,activity_state,activity_last_at,created_at,updated_at) VALUES('task','p',1,'worker','codex','idle',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO review(id,session_id,project_id,harness,interface_mode,agent_session_id,created_at,updated_at) VALUES('r','task','p','opencode','tui','first',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM review_usage_bindings WHERE review_id='r' AND native_id='first'`, 1)
	forkExec(t, db, `UPDATE review SET agent_session_id='second' WHERE id='r'`)
	forkExec(t, db, `UPDATE review SET agent_session_id='second',reviewer_handle_id='' WHERE id='r'`)
	forkCount(t, db, `SELECT COUNT(*) FROM review_usage_bindings WHERE review_id='r'`, 2)
	forkExec(t, db, `INSERT INTO review_reported_cost_events(binding_id,event_key,cost_nanos) SELECT id,'event',2000000000 FROM review_usage_bindings WHERE native_id='first'`)
	forkCount(t, db, `SELECT SUM(cost_nanos) FROM review_reported_cost_events`, 2000000000)
	forkExec(t, db, `DELETE FROM review WHERE id='r'`)
	forkCount(t, db, `SELECT COUNT(*) FROM review_usage_bindings`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM review_reported_cost_events`, 0)
}

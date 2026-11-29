package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestInputReceiptMigrationDoesNotBackfillStartedTurns(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129085612581); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('c','session','p','s','s',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_turns(id,conversation_id,handled_by_session_id,provider_turn_id,state,requested_at,started_at) VALUES('t','c','s','provider','running',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_input_receipts`, 0)
	forkExec(t, db, `INSERT INTO conversation_input_receipts(turn_id,provider_turn_id,accepted_at) VALUES('t','provider',CURRENT_TIMESTAMP)`)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_input_receipts`, 1)
	if err := goose.DownTo(db, "migrations", 20261129085612581); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_input_receipts`, 0)
}

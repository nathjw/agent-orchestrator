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

func TestReceiptedBatchLinkMigrationPreservesReceiptAndInvalidatesOnce(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129122802748); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('c','session','p','s','s',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_turns(id,conversation_id,handled_by_session_id,provider_turn_id,state,requested_at) VALUES('carrier','c','s','provider','running',CURRENT_TIMESTAMP),('source','c','s','','queued',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_messages(id,conversation_id,turn_id,sequence,role,origin,created_at,updated_at,message_metadata_json,authored_by_user) VALUES
        ('message','c','source',1,'user','automation',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'{"version":1,"sourceKind":"agent_message"}',0),
        ('authored','c','source',2,'user','automation',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'{"version":1,"sourceKind":"agent_message"}',1),
        ('legacy','c','source',3,'user','automation',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'',0),
        ('unknown','c','source',4,'user','automation',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'{"version":1,"sourceKind":"future"}',0)`)
	forkExec(t, db, `INSERT INTO conversation_input_receipts(turn_id,provider_turn_id,accepted_at) VALUES('carrier','provider','2026-11-29 03:00:00')`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_input_receipts WHERE accepted_at='2026-11-29 03:00:00'`, 1)
	forkCount(t, db, `SELECT revision FROM conversation_messages WHERE id='message'`, 0)
	forkExec(t, db, `DELETE FROM change_log`)
	for range 2 {
		forkExec(t, db, `UPDATE conversation_turns SET promoted_to_turn_id='carrier',batched_input=1,batch_delivery_kind='drain' WHERE id='source'`)
	}
	forkCount(t, db, `SELECT revision FROM conversation_messages WHERE id='message'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_messages WHERE id != 'message' AND revision != 0`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE event_type='session_updated' AND json_extract(payload,'$.conversationId')='c'`, 1)
	// Rolling back only the new migration preserves admission evidence.
	if err := goose.DownTo(db, "migrations", 20261129122802748); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_input_receipts WHERE accepted_at='2026-11-29 03:00:00'`, 1)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT revision FROM conversation_messages WHERE id='message'`, 1)
}

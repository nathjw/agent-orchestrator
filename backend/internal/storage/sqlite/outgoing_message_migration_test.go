package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestOutgoingMigrationDoesNotInventHistoricalSenderConversations(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129073815491); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "sender", "claude-code", 1)
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('sender-conversation','session','p','sender','sender',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,created_at,updated_at,message_metadata_json) VALUES('legacy','hash','sender','send','{"message":"original"}','target',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'{"version":1,"sender":{"kind":"session","sessionId":"sender"},"emitter":{"kind":"session","sessionId":"sender"}}')`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_activities WHERE id LIKE 'ao-outgoing:%'`, 0)
	// Recovery of old work must also avoid creating an event in today's owner.
	forkExec(t, db, `UPDATE coordination_work_requests SET accepted_at=CURRENT_TIMESTAMP WHERE id='legacy'`)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_activities WHERE id LIKE 'ao-outgoing:%'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE id='legacy' AND accepted_at IS NOT NULL`, 1)
	if err := goose.Down(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
}

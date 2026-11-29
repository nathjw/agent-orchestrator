package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestMessageMetadataMigrationLeavesLegacyFactsUntouched(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO coordination_work_requests(id,request_hash,caller_session_id,operation,payload_json,target_session_id,created_at,updated_at) VALUES('legacy','hash','caller','send','{"message":"[AO completion] arbitrary text"}','target',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.UpTo(db, "migrations", 20261129073815491); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE id='legacy' AND message_metadata_json='' AND payload_json='{"message":"[AO completion] arbitrary text"}' AND accepted_at IS NULL`, 1)
	for _, table := range []string{"conversation_messages", "coordination_work_requests", "reports"} {
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name='message_metadata_json' AND dflt_value="''"`, table).Scan(&count); err != nil || count != 1 {
			t.Fatal(table, count, err)
		}
	}
	if err := goose.Down(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM coordination_work_requests WHERE id='legacy' AND message_metadata_json=''`, 1)
}

func TestTransitionMessageMetadataMigrationPreservesLegacyOutbox(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129073815491); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "recipient", "claude-code", 1)
	forkExec(t, db, `INSERT INTO session_interface_transitions(id,session_id,source_mode,target_mode,policy,phase,created_at,updated_at) VALUES('transition','recipient','tui','chat','drain','requested',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO session_interface_transition_messages(transition_id,client_message_id,message,sender_session_id,authored_by_user,created_at) VALUES('transition','existing-id','[AO completion] original body','sender',1,CURRENT_TIMESTAMP)`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, `SELECT COUNT(*) FROM session_interface_transition_messages WHERE client_message_id='existing-id' AND message='[AO completion] original body' AND sender_session_id='sender' AND authored_by_user=1 AND delivered_at IS NULL AND message_intent='' AND message_summary='' AND message_metadata_json=''`, 1)
		if err := goose.Down(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
}

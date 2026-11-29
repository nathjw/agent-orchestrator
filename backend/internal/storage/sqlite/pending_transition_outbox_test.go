package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestPendingTransitionOutboxMigrationRetainsUnconfirmedEvidence(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129085612581); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "sender", "claude-code", 1)
	forkSession(t, db, "recipient", "claude-code", 2)
	forkExec(t, db, `UPDATE sessions SET runtime_launch_id='replacement' WHERE id='recipient'`)
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('sender-conversation','session','p','sender','sender',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO session_interface_transitions(id,session_id,source_mode,target_mode,policy,phase,created_at,updated_at) VALUES('transition','recipient','tui','chat','drain','failed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO session_interface_transition_messages(transition_id,client_message_id,message,sender_session_id,message_intent,message_summary,message_metadata_json,created_at) VALUES('transition','delivery','original','sender','guidance','Keep scope','{"version":1,"emitter":{"kind":"session","sessionId":"sender"},"sender":{"kind":"session","sessionId":"sender"},"recipient":{"kind":"session","sessionId":"recipient"},"intent":"guidance","summary":"Keep scope"}',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `UPDATE conversation_activities SET detail_json=json_set(detail_json,'$.deliveryMode','native','$.state','unconfirmed','$.runtimeLaunchId','original-launch','$.diagnostic','write outcome unknown')`)
	forkExec(t, db, `INSERT INTO session_interface_transition_messages(transition_id,client_message_id,message,authored_by_user,created_at) VALUES('transition','human','later human input',1,CURRENT_TIMESTAMP)`)
	var original string
	if err := db.QueryRow(`SELECT detail_json FROM conversation_activities`).Scan(&original); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, `SELECT COUNT(*) FROM pending_session_interface_transition_messages`, 1)
		forkCount(t, db, `SELECT COUNT(*) FROM pending_session_interface_transition_messages WHERE client_message_id='human'`, 1)
		forkCount(t, db, `SELECT COUNT(*) FROM session_interface_transition_messages WHERE delivered_at IS NULL`, 2)
		var after string
		if err := db.QueryRow(`SELECT detail_json FROM conversation_activities`).Scan(&after); err != nil || after != original {
			t.Fatalf("migration changed uncertainty/diagnostic: %s err=%v", after, err)
		}
		if err := goose.DownTo(db, "migrations", 20261129085612581); err != nil {
			t.Fatal(err)
		}
		forkCount(t, db, `SELECT COUNT(*) FROM sqlite_master WHERE name='pending_session_interface_transition_messages'`, 0)
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	// Exclusion is exact: other producers, payload conflicts, missing evidence
	// and accepted/retryable attempts must still reach the ordinary send path.
	for name, mutation := range map[string]string{
		"same launch":       `UPDATE sessions SET runtime_launch_id='original-launch' WHERE id='recipient'`,
		"missing launch":    `UPDATE conversation_activities SET detail_json=json_remove(detail_json,'$.runtimeLaunchId')`,
		"accepted receipt":  `UPDATE conversation_activities SET detail_json=json_set(detail_json,'$.state','sent')`,
		"failed prewrite":   `UPDATE conversation_activities SET detail_json=json_set(detail_json,'$.state','failed')`,
		"pending intake":    `UPDATE conversation_activities SET detail_json=json_set(detail_json,'$.state','pending')`,
		"non-native":        `UPDATE conversation_activities SET detail_json=json_set(detail_json,'$.deliveryMode','steer')`,
		"human author":      `UPDATE session_interface_transition_messages SET authored_by_user=1`,
		"different caller":  `UPDATE session_interface_transition_messages SET sender_session_id='other'`,
		"different content": `UPDATE session_interface_transition_messages SET message='different'`,
		"different intent":  `UPDATE session_interface_transition_messages SET message_intent='request'`,
		"different summary": `UPDATE session_interface_transition_messages SET message_summary='different'`,
		"different key":     `UPDATE session_interface_transition_messages SET client_message_id='other'`,
		"tracked producer":  `UPDATE session_interface_transition_messages SET message_metadata_json=json_set(message_metadata_json,'$.requestId','tracked') WHERE client_message_id='delivery'`,
		"daemon producer":   `UPDATE session_interface_transition_messages SET message_metadata_json=json_set(message_metadata_json,'$.emitter.kind','daemon') WHERE client_message_id='delivery'`,
	} {
		t.Run(name, func(t *testing.T) {
			forkExec(t, db, `SAVEPOINT eligibility`)
			t.Cleanup(func() { forkExec(t, db, `ROLLBACK TO eligibility`); forkExec(t, db, `RELEASE eligibility`) })
			forkExec(t, db, mutation)
			forkCount(t, db, `SELECT COUNT(*) FROM pending_session_interface_transition_messages`, 2)
		})
	}
}

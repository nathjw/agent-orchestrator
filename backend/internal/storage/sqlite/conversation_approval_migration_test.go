package sqlite

import "testing"

func TestConversationApprovalUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,current_session_id,approval_mode,created_at,updated_at) VALUES('c','session','s','s','default',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pending_launch_approvals`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_pending_permissions`, 0)
	forkExec(t, db, `INSERT INTO conversation_pending_permissions VALUES ('c','claude-code')`)
	forkCount(t, db, `SELECT COUNT(*) FROM conversations WHERE id='c' AND approval_mode='default'`, 1)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE conversations SET approval_mode='accept-edits' WHERE id='c'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='s' AND event_type='session_updated' AND json_extract(payload,'$.conversationId')='c'`, 1)
	forkExec(t, db, `UPDATE conversations SET approval_mode='accept-edits' WHERE id='c'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log`, 1)
}

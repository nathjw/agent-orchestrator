package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestConversationTransferManifestUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261208001750619); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	forkExec(t, db, `INSERT INTO conversations(id,scope,session_id,active_branch_id,created_at,updated_at) VALUES('c','session','s','b',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_branches(id,conversation_id,session_id,provider_conversation_id,created_at,handoff_note) VALUES('b','c','s','native',CURRENT_TIMESTAMP,'retained')`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_branches WHERE id='b' AND transfer_manifest='' AND handoff_note='retained'`, 1)
	forkExec(t, db, `UPDATE conversation_branches SET transfer_manifest='{"bundleDigest":"digest"}' WHERE id='b'`)
	if err := goose.Down(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_branches WHERE id='b' AND handoff_note='retained'`, 1)
}

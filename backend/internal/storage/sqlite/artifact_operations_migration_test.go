package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestArtifactOperationsMigrationPreservesHistoricalEvents(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261207124931581); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at) VALUES('c','session','p','s','s',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,summary,detail_json,created_at,updated_at) VALUES('a','c',1,'system','completed','Historical','{"event":"artifact"}',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_activities WHERE detail_json='{"event":"artifact"}'`, 1)
	forkExec(t, db, `INSERT INTO artifact_operations(session_id,request_id,input_json,result_json) VALUES('s','one','{}','{"partial":true}')`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM artifact_operations WHERE result_json='{"partial":true}'`, 1)
	if err := goose.DownTo(db, "migrations", 20261207124931581); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM conversation_activities`, 1)
}

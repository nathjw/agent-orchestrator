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

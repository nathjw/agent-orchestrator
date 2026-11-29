package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestDraftAuditMigrationRetainsQueueAndSurvivesItemDeletion(t *testing.T) {
	db := openForkBaselineTestDB(t)
	// Upgrade a database already at the current shipped completed-lane schema.
	if err := goose.UpTo(db, "migrations", 20261129004201021); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Lane',1,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,draft,created_at,updated_at) VALUES('draft','p','lane',1,'Brief','{}','hash',TRUE,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items WHERE id='draft' AND draft=TRUE AND prompt='Brief'`, 1)
	forkExec(t, db, `INSERT INTO work_queue_draft_mutations VALUES('draft','p',1,'delete','actor',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `DELETE FROM work_queue_items WHERE id='draft'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_draft_mutations WHERE actor_session_id='actor' AND action='delete'`, 1)
}

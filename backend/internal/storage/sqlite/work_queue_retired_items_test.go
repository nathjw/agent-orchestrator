package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestWorkQueueRetirementUpgradeAndDeletionPaths(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129011208066); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Lane',1024,CURRENT_TIMESTAMP)`)
	for _, id := range []string{"live", "human", "promoted", "cascade"} {
		forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,draft,created_at,updated_at) VALUES(?,'p','lane',1024,'Brief','{}','hash',TRUE,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, id)
	}
	forkExec(t, db, `INSERT INTO work_queue_draft_mutations VALUES('retired','p',1,'delete','actor',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_draft_mutations VALUES('live','p',1,'edit','actor',CURRENT_TIMESTAMP)`)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_retired_items WHERE id='retired'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_retired_items WHERE id='live'`, 0)
	forkExec(t, db, `DELETE FROM work_queue_items WHERE id='human'`)
	forkExec(t, db, `UPDATE work_queue_items SET draft=FALSE WHERE id='promoted'`)
	forkExec(t, db, `DELETE FROM work_queue_items WHERE id='promoted'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_retired_items WHERE id IN ('human','promoted') AND deleted_at IS NOT NULL`, 2)
	// Human deletion must not invent an agent audit actor.
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_draft_mutations`, 2)
	forkExec(t, db, `DELETE FROM project_work_queues WHERE project_id='p'`)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_items`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_retired_items`, 5)
	// Retained audit and identity facts outlive their original queue.
	forkCount(t, db, `SELECT COUNT(*) FROM work_queue_draft_mutations`, 2)
}

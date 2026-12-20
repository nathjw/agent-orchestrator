package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTaskAgentStateEventsUpgrade(t *testing.T) {
	db := idleDB(t)
	if err := goose.DownTo(db, "migrations", 20261220071234713); err != nil {
		t.Fatal(err)
	}
	idleProjects(t, db)
	idleSession(t, db, "lead", "p", "")
	idleExec(t, db, "UPDATE sessions SET is_terminated=FALSE WHERE id='lead'")
	idleSession(t, db, "agent", "p", "lead")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"task_agent_locked", "task_agent_archived", "task_agent_stop_pending"} {
		for range 2 {
			idleExec(t, db, "UPDATE sessions SET "+flag+"=TRUE WHERE id='agent'")
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='p' AND session_id='agent' AND event_type='session_updated' AND json_extract(payload,'$.taskParentId')='lead'`, 3)
	// A task created without a limit has no row until the first edit. With
	// zero spend, observing the cost afterwards will not emit an update.
	idleExec(t, db, "DELETE FROM change_log")
	idleExec(t, db, "INSERT INTO task_cost_limits(task_id,max_cost_usd) VALUES('lead',10)")
	idleExec(t, db, "UPDATE task_cost_limits SET reported_cost_usd=0 WHERE task_id='lead'")
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE project_id='p' AND session_id='lead' AND event_type='session_updated' AND json_extract(payload,'$.sessionId')='lead'`, 1)
}

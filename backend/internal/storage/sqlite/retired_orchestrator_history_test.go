package sqlite

import "testing"

func TestRetiredOrchestratorHistoryUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM retired_orchestrator_history`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='s'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_list('retired_orchestrator_history') WHERE on_delete='CASCADE'`, 2)
}

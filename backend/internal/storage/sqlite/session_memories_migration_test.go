package sqlite

import "testing"

func TestSessionMemoriesUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='s' AND use_memories=0`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE memory_directory=''`, 1)
	forkExec(t, db, `UPDATE sessions SET use_memories=1 WHERE id='s'`)
	forkExec(t, db, `UPDATE app_settings SET memory_directory='/memories'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='s' AND use_memories=1`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE memory_directory='/memories'`, 1)
}

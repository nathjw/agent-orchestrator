package sqlite

import "testing"

func TestSessionHarnessWriteGuards(t *testing.T) {
	db := openMigratedTestDBIn(t, t.TempDir())
	db.SetMaxOpenConns(1)
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "seed", "codex", 1)
	// Exercise the write guards independently of the column CHECK constraint.
	forkExec(t, db, "PRAGMA ignore_check_constraints=ON")
	for _, query := range []string{
		"INSERT INTO sessions(id,project_id,num,harness,activity_last_at,created_at,updated_at) VALUES('bad','p',2,'unknown',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)",
		"UPDATE sessions SET harness='opencode' WHERE id='seed'",
		"UPDATE sessions SET harness='unknown' WHERE id='seed'",
	} {
		if _, err := db.Exec(query); err == nil {
			t.Fatalf("accepted unsupported harness in %s", query)
		}
	}
	forkCount(t, db, "SELECT COUNT(*) FROM sessions WHERE harness='codex'", 1)
	forkExec(t, db, "UPDATE sessions SET harness='opencode-v2' WHERE id='seed'")
}

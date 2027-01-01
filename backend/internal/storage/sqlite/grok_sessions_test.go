package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestGrokUpgradeAdmitsSessionsAndUsage(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261231164858516); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "seed", "codex", 1)
	if _, err := db.Exec("UPDATE sessions SET harness='grok' WHERE id='seed'"); err == nil {
		t.Fatal("grok accepted before its migration")
	}
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM sessions WHERE id='seed' AND harness='codex'", 1)
	forkExec(t, db, "UPDATE sessions SET harness='grok' WHERE id='seed'")
	forkCount(t, db, "SELECT COUNT(*) FROM usage_collection_harnesses WHERE harness='grok'", 1)
	if _, err := db.Exec("UPDATE sessions SET harness='qwen' WHERE id='seed'"); err == nil {
		t.Fatal("retired ID accepted")
	}
}

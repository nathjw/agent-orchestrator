package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestOpenCodeUpgradePreservesSession(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261220023323771); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "seed", "opencode-v2", 1)
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM sessions WHERE id='seed' AND harness='opencode-v2'", 1)
	forkCount(t, db, "SELECT COUNT(*) FROM usage_collection_harnesses WHERE harness='opencode'", 0)
	if _, err := db.Exec("UPDATE sessions SET harness='opencode' WHERE id='seed'"); err == nil {
		t.Fatal("retired ID accepted")
	}
}

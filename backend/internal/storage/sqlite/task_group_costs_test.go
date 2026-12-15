package sqlite

import (
	"github.com/pressly/goose/v3"
	"testing"
)

func TestTaskGroupCostUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261215104619688); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, "INSERT INTO harness_cost_settings VALUES('opencode',0)")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM harness_cost_settings WHERE counts_towards_limit=0", 1)
	forkExec(t, db, "UPDATE harness_cost_settings SET counts_towards_limit=1")
	forkExec(t, db, "INSERT INTO harness_cost_settings VALUES('grok',0)")
	forkCount(t, db, "SELECT COUNT(*) FROM change_log WHERE json_extract(payload,'$.harnessCostsChanged')=1", 2)
}

package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTaskGroupCostUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261215104619688); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, "INSERT INTO harness_cost_settings VALUES('opencode-v2',0)")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM harness_cost_settings WHERE counts_towards_limit=0", 1)
	forkExec(t, db, "UPDATE harness_cost_settings SET counts_towards_limit=1")
	forkExec(t, db, "INSERT INTO harness_cost_settings VALUES('codex',0)")
	forkCount(t, db, "SELECT COUNT(*) FROM change_log WHERE json_extract(payload,'$.harnessCostsChanged')=1", 2)
}

func TestTaskGroupLimitUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261215114426498); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('budget','/budget',CURRENT_TIMESTAMP)")
	forkExec(t, db, "INSERT INTO task_groups(id,project_id,name,name_key,request_id,original_name) SELECT 'g',id,'A','a','r','A' FROM projects LIMIT 1")
	if err := goose.Up(db, "migrations"); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, "SELECT COUNT(*) FROM task_groups WHERE max_cost_usd IS NULL AND NOT cost_held AND NOT resume_required", 1)
	forkCount(t, db, "SELECT COUNT(*) FROM task_group_stops", 0)
}

package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTaskAutoMergeMigrationKeepsExistingTasksOptedOut(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "existing", "codex", 1)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM task_auto_merge`, 0)
	forkExec(t, db, `INSERT INTO task_auto_merge(task_id,enabled,state,reason) VALUES('existing',1,'pending','waiting')`)
	forkCount(t, db, `SELECT COUNT(*) FROM task_auto_merge WHERE task_id='existing' AND enabled=1 AND revision=1`, 1)
	forkExec(t, db, `UPDATE task_auto_merge SET enabled=0,state='off' WHERE task_id='existing'`)
	forkCount(t, db, `SELECT COUNT(*) FROM task_auto_merge WHERE enabled=1`, 0)
}

package sqlite

import (
	"testing"

	"github.com/pressly/goose/v3"
)

func TestTerminalInputMigrationFencesUnverifiedLiveHistory(t *testing.T) {
	db := openForkBaselineTestDB(t)
	if err := goose.UpTo(db, "migrations", 20261129042339828); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	for i, id := range []string{"live", "stopped", "completed", "chat"} {
		forkSession(t, db, id, "codex", i+1)
	}
	forkExec(t, db, `UPDATE sessions SET runtime_handle_id='handle',runtime_launch_id='launch',session_mode='tui',activity_state='idle'`)
	forkExec(t, db, `UPDATE sessions SET activity_state='exited' WHERE id='stopped'`)
	forkExec(t, db, `UPDATE sessions SET session_mode='chat' WHERE id='chat'`)
	forkExec(t, db, `UPDATE task_workflows SET lifecycle='completed',completion_reason='accepted' WHERE task_id='completed'`)
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM task_terminal_inputs WHERE session_id='live' AND finished=0 AND runtime_launch_id='launch'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_terminal_inputs`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM task_workflows WHERE task_id='completed' AND lifecycle='completed' AND completion_reason='accepted'`, 1)
}

package sqlite

import "testing"

func TestTaskReviewerSettingsUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `INSERT INTO task_reviewer_settings(session_id,settings_json) VALUES('s','{"reviewers":[]}')`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='s' AND event_type='session_updated'`, 1)
	forkExec(t, db, `UPDATE task_reviewer_settings SET settings_json='{"reviewers":[{"id":"primary"}]}' WHERE session_id='s'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='s' AND event_type='session_updated'`, 2)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM task_reviewer_settings WHERE json_extract(settings_json,'$.reviewers[0].id')='primary'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_list('task_reviewer_settings') WHERE "table"='sessions' AND on_delete='CASCADE'`, 1)
}

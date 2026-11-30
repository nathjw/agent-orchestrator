package sqlite

import "testing"

func TestDropSessionPreviewPreservesCapabilityAndCDC(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/scratch',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "codex", 1)
	forkExec(t, db, `UPDATE sessions SET preview_url='http://localhost:3000', preview_revision=7, browser_capability_verifier='keep' WHERE id='s'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name IN ('preview_url','preview_revision')`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('shell_terminals') WHERE name='preview_capability_verifier'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='s' AND browser_capability_verifier='keep'`, 1)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE sessions SET display_name='Renamed', activity_state='waiting_input' WHERE id='s'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='s' AND event_type='session_updated' AND json_extract(payload,'$.activity')='waiting_input' AND json_type(payload,'$.previewUrl') IS NULL AND json_type(payload,'$.previewRevision') IS NULL`, 1)
}

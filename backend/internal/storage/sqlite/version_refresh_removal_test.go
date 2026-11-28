package sqlite

import "testing"

func TestVersionRefreshPreferenceUpgradePreservesOtherSettings(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `UPDATE app_settings SET version_refresh=0, default_session_mode='chat', session_retention_days=42, account_handoff=1, limit_history=1, harness_defaults='{"codex":{"disabledModels":["hidden"]}}' WHERE id=1`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('app_settings') WHERE name='version_refresh'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE id=1 AND default_session_mode='chat' AND session_retention_days=42 AND account_handoff=1 AND limit_history=1 AND json_extract(harness_defaults,'$.codex.disabledModels[0]')='hidden'`, 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
}

func TestVersionSwitchFailureUpgradePreservesSessionAndChangeEvents(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "kept", "codex", 1)
	forkExec(t, db, `UPDATE sessions SET agent_session_id='native-kept', stale_binary_since=CURRENT_TIMESTAMP, stale_binary_version='installed', stale_binary_launch='original', stale_binary_switch_failed_at=CURRENT_TIMESTAMP WHERE id='kept'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name='stale_binary_switch_failed_at'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='kept' AND agent_session_id='native-kept' AND stale_binary_since IS NOT NULL AND stale_binary_version='installed' AND stale_binary_launch='original'`, 1)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE sessions SET stale_binary_launch='next' WHERE id='kept'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='kept' AND event_type='session_updated'`, 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
}

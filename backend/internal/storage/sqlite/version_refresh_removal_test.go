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

func TestStaleBinaryUpgradePreservesSessionReleaseAndChangeEvents(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "kept", "codex", 1)
	forkExec(t, db, `UPDATE sessions SET agent_session_id='native-kept', controller_generation='launch-kept', stale_binary_since=CURRENT_TIMESTAMP, stale_binary_version='installed', stale_binary_launch='original', stale_binary_switch_failed_at=CURRENT_TIMESTAMP WHERE id='kept'`)
	forkExec(t, db, `INSERT INTO managed_harness_releases(harness,release,updated_at) VALUES('codex','release-kept',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO session_harness_releases(session_id,launch,harness,release) VALUES('kept','launch-kept','codex','release-kept')`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_table_info('sessions') WHERE name LIKE 'stale_binary_%'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='kept' AND agent_session_id='native-kept' AND controller_generation='launch-kept'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM session_harness_releases WHERE session_id='kept' AND launch='launch-kept' AND harness='codex' AND release='release-kept'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM managed_harness_releases WHERE harness='codex' AND release='release-kept'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
	forkExec(t, db, `DELETE FROM change_log`)
	forkExec(t, db, `UPDATE sessions SET display_name='renamed' WHERE id='kept'`)
	forkCount(t, db, `SELECT COUNT(*) FROM change_log WHERE session_id='kept' AND event_type='session_updated'`, 1)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
}

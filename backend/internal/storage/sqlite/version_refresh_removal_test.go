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

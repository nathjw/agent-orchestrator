package sqlite

import "testing"

func TestPromptGuidanceUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `UPDATE app_settings SET session_retention_days=17`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE prompt_guidance='{}' AND session_retention_days=17`, 1)
	forkExec(t, db, `UPDATE app_settings SET prompt_guidance='{"review":"Check cancellation"}'`)
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	forkCount(t, db, `SELECT COUNT(*) FROM app_settings WHERE json_extract(prompt_guidance,'$.review')='Check cancellation'`, 1)
}

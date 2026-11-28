package sqlite

import (
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestLegacySwitchPurgeRetainsCurrentSessionState(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "retained", "codex", 1)
	forkExec(t, db, `INSERT INTO agent_switches(id,session_id,idempotency_key,request_fingerprint,from_harness,target_harness,source_generation_id,requested_at,updated_at) VALUES('old-switch','retained','old-key',?,'codex','claude-code','old-generation',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, "v1:"+strings.Repeat("a", 64))
	for range 2 {
		if err := goose.Up(db, "migrations"); err != nil {
			t.Fatal(err)
		}
	}
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE name LIKE '%agent_switches%'`, 0)
	forkCount(t, db, `SELECT COUNT(*) FROM sessions WHERE id='retained'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM sqlite_schema WHERE type='table' AND name='agent_native_sessions'`, 1)
}

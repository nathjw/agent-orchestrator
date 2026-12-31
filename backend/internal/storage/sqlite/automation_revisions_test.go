package sqlite

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/stretchr/testify/require"
)

func TestAutomationRevisionUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	const rule = "DTSTART;TZID=Asia/Calcutta:20260825T090000\nRRULE:FREQ=DAILY;INTERVAL=3"
	forkExec(t, db, `INSERT INTO automations(id,project_id,display_name,prompt,kind,harness,model,mode,effort,
 template_id,use_case,rrule_text,timezone,next_run_at,last_run_at,created_at,updated_at)
 VALUES('a','p','Review','original','orchestrator','codex','m','agent','high',
 'daily_pr_review_v1','pr_review',?,'Asia/Calcutta','2026-08-28 03:30:00','2026-08-25 03:30:00',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, rule)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,session_id,created_at,updated_at)
 VALUES('old','a','2026-08-22 03:30:00','completed','s',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP),
 ('claimed','a','2026-08-25 03:30:00','spawning',NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `UPDATE sessions SET automation_run_id='old' WHERE id='s'`)
	require.NoError(t, migrate(db))
	require.NoError(t, migrate(db))
	forkCount(t, db, `SELECT count(*) FROM automation_versions WHERE automation_id='a' AND revision=1`, 1)
	forkCount(t, db, `SELECT count(*) FROM automations WHERE id='a' AND next_run_at='2026-08-28 03:30:00' AND last_run_at='2026-08-25 03:30:00'`, 1)
	forkCount(t, db, `SELECT count(*) FROM automation_runs WHERE revision IS NULL`, 2)
	forkCount(t, db, `SELECT count(*) FROM automation_runs JOIN sessions ON sessions.automation_run_id=automation_runs.id WHERE session_id='s' AND automation_runs.id='old'`, 1)
	forkExec(t, db, `UPDATE automations SET prompt='edited', revision=revision+1 WHERE id='a'`)
	v, err := gen.New(db).GetAutomationDispatch(t.Context(), "claimed")
	require.NoError(t, err)
	require.False(t, v.AutomationWorker)
	forkCount(t, db, "SELECT count(*) FROM sessions WHERE automation_worker", 0)
	require.Equal(t, "original", v.Prompt)
	require.Equal(t, rule, v.RruleText)
	require.Equal(t, "Asia/Calcutta", v.Timezone)
	require.Equal(t, "orchestrator", v.Kind)
	require.Equal(t, "m", v.Model)
	require.Equal(t, "high", v.Effort)
	require.Equal(t, "daily_pr_review_v1", v.TemplateID)
	_, err = db.Exec(`UPDATE automation_versions SET prompt='overwrite'`)
	require.ErrorContains(t, err, "immutable")
	forkCount(t, db, `SELECT count(*) FROM pragma_foreign_key_check`, 0)
}

package sqlite

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/pressly/goose/v3"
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

func TestStandaloneAutomationUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231100020682))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automations(id,project_id,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at,automation_worker)
 VALUES('old','p','Daily','before','worker','codex','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`)
	forkExec(t, db, `UPDATE automations SET revision=2,prompt='after' WHERE id='old'`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision) VALUES('queued','old',CURRENT_TIMESTAMP,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`)
	require.NoError(t, goose.Up(db, "migrations"))
	forkCount(t, db, "SELECT COUNT(*) FROM automation_versions WHERE target='project' AND automation_worker AND project_id='p'", 2)
	forkCount(t, db, "SELECT COUNT(*) FROM automation_runs WHERE NOT standalone AND revision=1", 1)
	require.NoError(t, goose.DownTo(db, "migrations", 20261231100020682))
	require.NoError(t, goose.Up(db, "migrations"))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,account_id,model,effort,rrule_text,timezone,next_run_at,created_at,updated_at,automation_worker)
 VALUES('new','standalone','Daily','clean','worker','codex','test','m','low','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`)
	forkCount(t, db, "SELECT COUNT(*) FROM projects", 1)
	forkCount(t, db, "SELECT COUNT(*) FROM automations WHERE project_id IS NULL AND target='standalone'", 1)
	forkExec(t, db, "DELETE FROM projects WHERE id='p'")
	forkCount(t, db, "SELECT COUNT(*) FROM automations", 1)
	forkCount(t, db, "SELECT COUNT(*) FROM automation_versions WHERE automation_id='new'", 1)
	forkCount(t, db, "SELECT COUNT(*) FROM pragma_foreign_key_check", 0)
}

func TestAutomationWorktreeUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231111219384))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	const insert = `INSERT INTO automations(id,target,project_id,display_name,prompt,kind,harness,account_id,model,effort,rrule_text,timezone,next_run_at,created_at,updated_at,automation_worker)
 VALUES(?,?,?,'Daily','clean','worker','codex',?,'m','low','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`
	forkExec(t, db, insert, "old", "standalone", nil, "explicit")
	forkExec(t, db, insert, "project", "project", "p", "")
	require.NoError(t, goose.Up(db, "migrations"))
	forkCount(t, db, `SELECT COUNT(*) FROM automations WHERE target='standalone' AND project_id IS NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_versions WHERE target='project' AND project_id='p'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_versions`, 2)
	require.NoError(t, goose.DownTo(db, "migrations", 20261231111219384))
	forkCount(t, db, `SELECT COUNT(*) FROM automations WHERE target='standalone' AND project_id IS NULL`, 1)
	_, err := db.Exec(insert, "unsupported", "worktree", "p", "explicit")
	require.Error(t, err)
	_, err = db.Exec(`UPDATE automations SET target='worktree' WHERE id='project'`)
	require.Error(t, err)
	require.NoError(t, goose.Up(db, "migrations"))
	forkCount(t, db, `SELECT COUNT(*) FROM automation_versions`, 2)
	_, err = db.Exec(insert, "wrong", "worktree", nil, "explicit")
	require.Error(t, err)
	_, err = db.Exec(insert, "invalid", "worktree", "p", "")
	require.Error(t, err)
	forkExec(t, db, insert, "run", "worktree", "p", "explicit")
	forkExec(t, db, `UPDATE automations SET revision=2,prompt='next' WHERE id='run'`)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_versions WHERE target='worktree' AND project_id='p' AND account_id='explicit'`, 2)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
}

func TestAutomationControlsUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231120007986))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "s", "claude-code", 1)
	forkExec(t, db, `INSERT INTO automations(id,project_id,display_name,prompt,kind,rrule_text,timezone,next_run_at,created_at,updated_at,enabled)
        VALUES('a','p','Daily','review','worker','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,0)`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,attempt_count,lease_expires_at,created_at,updated_at,revision)
        VALUES('reserved','a','2026-01-01','spawning',2,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1),
              ('pending','a','2026-01-02','pending',0,NULL,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`)
	forkExec(t, db, `UPDATE sessions SET automation_run_id='reserved' WHERE id='s'`)
	require.NoError(t, migrate(db))
	forkCount(t, db, `SELECT COUNT(*) FROM sessions s JOIN automation_runs r ON r.id=s.automation_run_id
        WHERE r.id='reserved' AND r.status='spawning' AND NOT r.held AND r.attempt_count=2 AND r.lease_expires_at IS NOT NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_runs WHERE id='pending' AND held AND source='scheduled'`, 1)
	const insert = `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,source,request_id)
        VALUES(?,'a','2026-01-02','pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,?,?)`
	forkExec(t, db, insert, "manual", "manual", "request")
	_, err := db.Exec(insert, "duplicate", "manual", "request")
	require.Error(t, err)
	_, err = db.Exec(insert, "duplicate", "scheduled", nil)
	require.Error(t, err)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
}

func TestAutomationReservationHoldUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231132247116))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automations(id,project_id,display_name,prompt,kind,rrule_text,timezone,next_run_at,created_at,updated_at,enabled,archived_at)
        VALUES('a','p','Daily','review','worker','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,0,CURRENT_TIMESTAMP),
              ('b','p','Daily','review','worker','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,0,NULL)`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,source,request_id)
        VALUES('claim','a',CURRENT_TIMESTAMP,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'manual','first'),
              ('queued','a',CURRENT_TIMESTAMP,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'manual','second'),
              ('paused','b',CURRENT_TIMESTAMP,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'manual','third')`)
	require.NoError(t, migrate(db))
	forkCount(t, db, `SELECT COUNT(*) FROM automation_runs WHERE id='claim' AND status='spawning' AND hold_on_release AND NOT held`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_runs WHERE id='queued' AND held`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_runs WHERE id='paused' AND NOT hold_on_release AND NOT held`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM pragma_foreign_key_check`, 0)
	require.Error(t, goose.DownTo(db, "migrations", 20261231132247116))
	forkExec(t, db, `UPDATE automation_runs SET status='running' WHERE id='claim'`)
	require.NoError(t, goose.DownTo(db, "migrations", 20261231132247116))
}

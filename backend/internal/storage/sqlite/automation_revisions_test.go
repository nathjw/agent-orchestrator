package sqlite

import (
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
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
	require.Equal(t, "project", v.Target)
	forkCount(t, db, "SELECT count(*) FROM sessions WHERE automation_invocation", 0)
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
	require.NoError(t, goose.UpTo(db, "migrations", 20261231135613645))
	forkCount(t, db, "SELECT COUNT(*) FROM automation_versions WHERE target='project' AND automation_worker AND project_id='p'", 2)
	forkCount(t, db, "SELECT COUNT(*) FROM automation_runs WHERE NOT standalone AND revision=1", 1)
	require.NoError(t, goose.DownTo(db, "migrations", 20261231100020682))
	require.NoError(t, goose.UpTo(db, "migrations", 20261231135613645))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,account_id,model,effort,rrule_text,timezone,next_run_at,created_at,updated_at,automation_worker)
 VALUES('new','standalone','Daily','clean','worker','codex','test','m','low','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`)
	forkCount(t, db, "SELECT COUNT(*) FROM projects", 1)
	forkCount(t, db, "SELECT COUNT(*) FROM automations WHERE project_id IS NULL AND target='standalone'", 1)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,source,request_id,claimed_at,lease_expires_at)
 VALUES('claimed','old',CURRENT_TIMESTAMP,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,2,'manual','request',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automations(id,project_id,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at) VALUES('ordinary','p','Daily','work','worker','codex','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision) VALUES('ordinary-run','ordinary',CURRENT_TIMESTAMP,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`)
	require.NoError(t, migrate(db))
	forkCount(t, db, `SELECT COUNT(*) FROM automations WHERE id='old' AND NOT enabled AND archived_at IS NOT NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_runs WHERE id IN ('queued','claimed') AND status='cancelled' AND stage='cancelled' AND claimed_at IS NULL AND lease_expires_at IS NULL`, 2)
	q := gen.New(db)
	next, err := q.GetNextClaimableAutomationRun(t.Context())
	require.NoError(t, err)
	require.EqualValues(t, "ordinary-run", next.ID)
	forkExec(t, db, `UPDATE automation_runs SET status='spawning' WHERE id='ordinary-run'`)
	dispatch, err := q.GetAutomationDispatch(t.Context(), next.ID)
	require.NoError(t, err)
	require.Equal(t, "work", dispatch.Prompt)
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
	require.NoError(t, goose.UpTo(db, "migrations", 20261231135613645))
	forkCount(t, db, `SELECT COUNT(*) FROM automations WHERE target='standalone' AND project_id IS NULL`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_versions WHERE target='project' AND project_id='p'`, 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_versions`, 2)
	require.NoError(t, goose.DownTo(db, "migrations", 20261231111219384))
	forkCount(t, db, `SELECT COUNT(*) FROM automations WHERE target='standalone' AND project_id IS NULL`, 1)
	_, err := db.Exec(insert, "unsupported", "worktree", "p", "explicit")
	require.Error(t, err)
	_, err = db.Exec(`UPDATE automations SET target='worktree' WHERE id='project'`)
	require.Error(t, err)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231135613645))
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

// Exercise the actual pre-upgrade constraints, cascades and immutable snapshots.
func TestAutomationScheduledAgentUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231135613645))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO agent_accounts(id,provider,home,created_at) VALUES('login','claude','/login',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "cli", "claude-code", 1)
	const insert = `INSERT INTO automations(id,target,project_id,display_name,prompt,kind,harness,account_id,model,effort,rrule_text,timezone,next_run_at,created_at,updated_at,automation_worker)
 VALUES(?,?,?,'Daily','clean','worker','claude-code',?,'m','low','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,?)`
	forkExec(t, db, insert, "keep", "project", "p", "", false)
	forkExec(t, db, insert, "shared", "worktree", "p", "login", true)
	forkExec(t, db, insert, "a", "standalone", nil, "claude-api-aaa", true)
	forkExec(t, db, insert, "b", "worktree", "p", "claude-api-bbb", true)
	for _, target := range []string{"standalone", "worktree"} {
		var project any
		if target == "worktree" {
			project = "p"
		}
		for _, state := range []string{"active", "paused", "archived"} {
			id := target + "-" + state
			forkExec(t, db, insert, id, target, project, "claude-api-"+id, true)
			forkExec(t, db, `UPDATE automations SET revision=2,enabled=?,archived_at=CASE WHEN ? THEN CURRENT_TIMESTAMP END WHERE id=?`, state == "active", state == "archived", id)
			forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,worktree_project_id,held,claimed_at,lease_expires_at)
				VALUES(?,?,1,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,?,coalesce(?,''),?,NULL,NULL),
				(?,?,2,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,2,?,coalesce(?,''),0,'2000-01-01','2000-01-02')`,
				id+"-timer", id, project == nil, project, state != "active", id+"-stale", id, project == nil, project)
		}
	}
	forkExec(t, db, `INSERT INTO automation_requests VALUES('orphan','f','{"id":"gone","accountId":"claude-api-gone"}'),('orphan-control','f','{"run":{"automationId":"gone"}}')`)
	forkExec(t, db, `UPDATE automations SET enabled=0,archived_at=CURRENT_TIMESTAMP,revision=2 WHERE id='a'`)
	forkExec(t, db, `UPDATE automations SET account_id='changed', revision=2 WHERE id='b'`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,worktree_project_id,held,stop_requested)
 VALUES('hold','a',1,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'',1,0),
 ('claim','a',2,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'',0,0),
 ('done','a',3,'completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'',0,0),
 ('live','b',1,'running',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'p',0,1),
 ('ordinary','keep',CURRENT_TIMESTAMP,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'',0,0)`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,source,request_id,retry_of,retry_context)
 VALUES('retry','a',4,'failed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'retry','attempt','done','{}')`)
	forkExec(t, db, `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at,task_type,automation_worker,automation_run_id,auto_inject_ci,auto_inject_review)
 VALUES('owned','p',2,'worker','claude-code','chat','/old',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'planning',1,'live',0,0)`)
	forkExec(t, db, `UPDATE automation_runs SET session_id='owned' WHERE id='live'`)
	forkExec(t, db, `INSERT INTO session_worktrees(session_id,repo_name,branch,base_sha,worktree_path) VALUES('owned','root','old','sha','/old')`)
	forkExec(t, db, `INSERT INTO session_artifacts(id,session_id,path,created_at) VALUES('artifact','owned','answer',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automation_requests VALUES('create','f','{"id":"a"}'),('archive','f','{"automation":{"id":"b"}}'),('attempt','f','{"run":{"automationId":"a"}}'),('stop','f','{"run":{"automationId":"b"}}'),('other','f','{"id":"keep"}')`)
	for i := range 2 {
		require.NoError(t, migrate(db))
		forkCount(t, db, "SELECT count(*) FROM sqlite_schema WHERE name='invocation_cleanup' OR sql LIKE '%automation_worker%'", 0)
		next, err := gen.New(db).GetNextClaimableAutomationRun(t.Context())
		require.NoError(t, err)
		require.EqualValues(t, "ordinary", next.ID)
		forkCount(t, db, `SELECT count(*) FROM automations`, 2+i)
		forkCount(t, db, `SELECT count(*) FROM automation_versions`, 2+i)
		forkCount(t, db, `SELECT count(*) FROM automation_runs WHERE id<>'ordinary'`, 0)
		forkCount(t, db, `SELECT count(*) FROM automation_requests WHERE request_id<>'other'`, i)
		forkCount(t, db, `SELECT count(*) FROM automation_requests`, 1+i)
		forkCount(t, db, `SELECT count(*) FROM sessions WHERE id='owned' AND is_terminated AND automation_invocation AND automation_run_id IS NULL`, 1)
		forkCount(t, db, `SELECT count(*) FROM session_cleanup_facts WHERE session_id='owned' AND workspace_disposition='failed' AND next_attempt_at IS NULL`, 1)
		forkCount(t, db, `SELECT count(*) FROM sessions WHERE id='cli' AND NOT automation_invocation AND NOT is_terminated`, 1)
		forkCount(t, db, `SELECT count(*) FROM session_worktrees WHERE session_id='owned'`, 0)
		forkCount(t, db, `SELECT count(*) FROM session_artifacts WHERE id='artifact'`, 1)
		forkCount(t, db, `SELECT count(*) FROM agent_accounts WHERE id='login'`, 1)
		forkCount(t, db, `SELECT count(*) FROM pragma_foreign_key_check`, 0)
		forkCount(t, db, `SELECT count(*) FROM goose_db_version WHERE version_id=20261231100020682 AND is_applied`, 1)
		if i == 1 {
			forkCount(t, db, "SELECT count(*) FROM automations WHERE id='after' AND approval_mode='default' AND account_id='login'", 1)
			forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE automation_id='after'", 1)
			forkCount(t, db, "SELECT count(*) FROM automation_requests WHERE request_id='create'", 1)
			continue
		}
		forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,approval_mode,account_id,rrule_text,timezone,next_run_at,created_at,updated_at)
			VALUES('after','standalone','Next','ordinary','worker','codex','default','login','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
		forkExec(t, db, `INSERT INTO automation_requests VALUES('create','new','{"id":"after"}')`)
	}
}

func TestAutomationEventsUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101004810295))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,account_id,approval_mode,use_memories,memory_scope,rrule_text,timezone,next_run_at,created_at,updated_at)
        VALUES('a','standalone','Daily','report','worker','codex','chosen','default',1,'host','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,source,request_id)
        VALUES('timer','a',1,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'scheduled',NULL),
              ('manual','a',1,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'manual','req')`)
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_subscriptions", 0)
	forkCount(t, db, "SELECT count(*) FROM automation_runs WHERE event_input=''", 2)
	forkExec(t, db, `UPDATE automations SET revision=2,rrule_text='',event_trigger='{"kind":"event","source":"fixture","scope":"host","match":"all"}' WHERE id='a'`)
	forkCount(t, db, "SELECT count(*) FROM automation_subscriptions WHERE stream='fixture@host' AND baseline", 1)
	// Deferred checks may finish after a newer decision.
	q := gen.New(db)
	for _, seq := range []int64{2, 1} {
		require.NoError(t, q.CheckpointAutomation(t.Context(), gen.CheckpointAutomationParams{AutomationID: "a", Checkpoint: seq}))
	}
	forkCount(t, db, "SELECT count(*) FROM automation_subscriptions WHERE automation_id='a' AND checkpoint=2", 1)
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE account_id='chosen' AND approval_mode='default' AND use_memories AND memory_scope='host'", 2)
	const insert = `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,event_input)
        VALUES(?,'a',?,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,?,1,?)`
	const first = `{"source":"fixture","scope":"host","id":"1"}`
	forkExec(t, db, insert, "first", 1, 2, first)
	forkExec(t, db, insert, "second", 1, 2, `{"source":"fixture","scope":"host","id":"2"}`)
	forkExec(t, db, "UPDATE automations SET revision=3,prompt='new' WHERE id='a'")
	_, err := db.Exec(insert, "replay", 2, 3, first)
	require.ErrorContains(t, err, "UNIQUE")
	_, err = db.Exec(insert, "duplicate-timer", 1, 1, "")
	require.ErrorContains(t, err, "UNIQUE")
	forkCount(t, db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
}

func TestAutomationEventDeliveryUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101015608429))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,approval_mode,rrule_text,timezone,next_run_at,created_at,updated_at,event_trigger)
        VALUES('subscriber','standalone','Inbox','report','worker','codex','default','','',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,
        '{"kind":"event","source":"ao.run.created","scope":"host","match":"all"}')`)
	forkExec(t, db, "UPDATE automation_sources SET cursor='1' WHERE stream='ao.run.created@host'")
	forkExec(t, db, `INSERT INTO automation_runs(sequence,id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,event_input)
        VALUES(1,'read','subscriber',1,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,''),
        (2,'next','subscriber',2,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'{"source":"external","scope":"team","id":"1","origin":["upstream"]}')`)
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT COUNT(*) FROM automation_run_creations", 1)
	forkCount(t, db, `SELECT COUNT(*) FROM automation_run_creations WHERE id='next' AND source='event' AND origin='["upstream"]'`, 1)
	forkExec(t, db, "DELETE FROM automation_runs WHERE id='next'")
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(t.Context(), "UPDATE automation_sources SET cursor='2' WHERE stream='ao.run.created@host'")
	require.NoError(t, err)
	var left int
	require.NoError(t, tx.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM automation_run_creations").Scan(&left))
	require.Zero(t, left)
	require.NoError(t, tx.Rollback())
	forkCount(t, db, "SELECT COUNT(*) FROM automation_run_creations", 1)
	forkExec(t, db, "UPDATE automation_sources SET cursor='2' WHERE stream='ao.run.created@host'")
	forkCount(t, db, "SELECT COUNT(*) FROM automation_run_creations", 0)
}

func TestAutomationCheckpointUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	const before = 20270101021611978
	require.NoError(t, goose.UpTo(db, "migrations", before))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at,approval_mode,use_memories,memory_scope,event_trigger)
    VALUES('a','standalone','Inbox','check','worker','codex','','',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'default',1,'host',
    '{"kind":"event","source":"fixture","scope":"host","match":"all"}')`)
	require.NoError(t, migrate(db))
	forkCount(t, db, `SELECT count(*) FROM automation_versions WHERE NOT continue_conversation AND checkpoint_name='' AND use_memories AND memory_scope='host' AND approval_mode='default'`, 1)
	require.NoError(t, goose.DownTo(db, "migrations", before))
	forkCount(t, db, `SELECT count(*) FROM automation_config WHERE json_extract(event_trigger,'$.source')='fixture'`, 1)
	require.NoError(t, migrate(db))
	forkExec(t, db, `UPDATE automations SET revision=2, continue_conversation=1, checkpoint_name='cursor.txt'`)
	forkCount(t, db, `SELECT count(*) FROM automation_versions WHERE continue_conversation AND checkpoint_name='cursor.txt' AND revision=2 AND json_extract(event_trigger,'$.source')='fixture'`, 1)
	forkCount(t, db, `SELECT count(*) FROM pragma_foreign_key_check`, 0)
	require.Error(t, goose.DownTo(db, "migrations", before))
}

func TestAutomationTaskCompletionUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101024231452))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkSession(t, db, "old", "codex", 1)
	forkSession(t, db, "derived", "codex", 2)
	forkExec(t, db, "UPDATE sessions SET automation_launch_completed=TRUE WHERE id='old'")
	forkExec(t, db, "UPDATE task_workflows SET lifecycle='completed',completed_at=CURRENT_TIMESTAMP WHERE task_id='old'")
	forkExec(t, db, `INSERT INTO session_forks(fork_session_id,source_session_id,root_session_id,fork_number,created_at)
        VALUES('derived','old','old',1,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO project_work_queues(project_id,created_at,updated_at) VALUES('p',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_lanes(id,project_id,name,position,created_at) VALUES('lane','p','Lane',1,CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO work_queue_items(id,project_id,lane_id,position,prompt,settings_json,creation_hash,draft,raised_by_session_id,created_at,updated_at)
        VALUES('draft','p','lane',1,'Brief','{}','hash',TRUE,'derived',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_queue_origins WHERE item_id='draft'", 1)
	forkCount(t, db, "SELECT count(*) FROM task_completion_events", 0)
	forkCount(t, db, "SELECT count(*) FROM automation_session_origins", 2)
	forkSession(t, db, "grandchild", "codex", 3)
	forkExec(t, db, `INSERT INTO session_forks(fork_session_id,source_session_id,root_session_id,fork_number,created_at)
        VALUES('grandchild','derived','old',2,CURRENT_TIMESTAMP)`)
	forkCount(t, db, "SELECT count(*) FROM automation_session_origins WHERE session_id='grandchild'", 1)
	forkCount(t, db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
}

func TestAutomationTaskCompletionUpgradeDirectSpawn(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101024231452))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	for i, id := range []string{"owner", "pending", "delivered", "workflow", "unrelated", "mismatch", "native"} {
		forkSession(t, db, id, "codex", i+1)
	}
	forkExec(t, db, "UPDATE sessions SET automation_launch_completed=TRUE WHERE id='owner'")
	forkExec(t, db, `INSERT INTO workflow_chat_openings(root,epoch,sender,reserved_at)
		SELECT task_id,epoch,'owner',CURRENT_TIMESTAMP FROM task_workflows WHERE task_id='pending'`)

	metadata := func(parent, child domain.SessionID, id string, intent domain.MessageIntent) *domain.MessageMetadata {
		sender := domain.SessionMessageIdentity(domain.SessionRecord{ID: parent, ProjectID: "p"})
		recipient := domain.SessionMessageIdentity(domain.SessionRecord{ID: child, ProjectID: "p"})
		meta := domain.NewMessageMetadata(domain.MessageSourceAgent, id, domain.MessagePurpose{Intent: intent}, sender)
		meta.Sender, meta.Recipient = &sender, &recipient
		return meta
	}
	message := func(key string, meta *domain.MessageMetadata) {
		t.Helper()
		child := meta.Recipient.SessionID
		forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,session_id,current_session_id,created_at,updated_at)
			VALUES(?,'session','p',?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, child, child, child)
		forkExec(t, db, `INSERT INTO conversation_messages(id,conversation_id,sequence,role,origin,client_message_id,sender_session_id,message_metadata_json,created_at,updated_at)
			VALUES(?,?,1,'user','human',?,?,?,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, key, child, key, meta.Sender.SessionID, meta.JSON())
	}
	message("spawn:delivered", metadata("owner", "delivered", "spawn:delivered", domain.MessageIntentTaskStartRequest))
	// Workflow delivery uses its own key, preserving the original spawn ID in metadata.
	message("workflow-key", metadata("delivered", "workflow", "spawn:workflow", domain.MessageIntentTaskStartRequest))
	message("ordinary", metadata("owner", "unrelated", "ordinary", domain.MessageIntentRequest))
	message("other-key", metadata("owner", "mismatch", "spawn:other", domain.MessageIntentTaskStartRequest))

	// Native prompts leave only a reservation in the sender's conversation.
	forkExec(t, db, `INSERT INTO conversations(id,scope,project_id,current_session_id,created_at,updated_at)
		VALUES('project','project','p','owner',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	opening := metadata("owner", "native", "spawn:native", domain.MessageIntentTaskStartRequest)
	forkExec(t, db, `INSERT INTO conversation_activities(id,conversation_id,sequence,kind,status,detail_json,created_at,updated_at)
		VALUES(?,'project',1,'ao_action','pending',json_object('action','message.outgoing','sourceKind','native_send','messageMetadata',json(?)),CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`,
		domain.OutgoingDeliveryActivityID("native", opening.ID), opening.JSON())
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_session_origins WHERE session_id IN ('pending','delivered','workflow','native')", 4)
	forkCount(t, db, "SELECT count(*) FROM automation_session_origins WHERE session_id IN ('unrelated','mismatch')", 0)
}

func TestAutomationWorkspaceUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101032324051))
	forkExec(t, db, `INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)`)
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at)
 VALUES('digest','standalone','Daily','review','worker','codex','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.NoError(t, migrate(db))
	_, err := db.Exec(`UPDATE automations SET target='worktree', project_id='p'`)
	require.ErrorContains(t, err, "invalid automation target")
	forkExec(t, db, `UPDATE automations SET target='worktree', project_id='p', revision=2`)
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE revision=1 AND target='standalone' AND project_id=''", 1)
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE revision=2 AND target='worktree' AND project_id='p'", 1)
}

func TestAutomationProviderReaderUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101035326360))
	forkExec(t, db, "INSERT INTO automation_sources(stream,cursor,gaps) VALUES('ao.run.created@host','12',1)")
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_sources WHERE cursor='12' AND gaps=1 AND next_poll_at IS NULL AND NOT resync_required AND failures=0", 1)
}

func TestAutomationProviderSweepUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101042423731))
	forkExec(t, db, "INSERT INTO automation_sources(stream,cursor,more) VALUES('fixture@team','in-progress',TRUE)")
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_sources WHERE cursor='in-progress' AND more", 1)
	forkCount(t, db, "SELECT count(*) FROM provider_cooldowns", 0)
	q := gen.New(db)
	for _, ms := range []int64{100, 200, 50} {
		require.NoError(t, q.ExtendProviderCooldown(t.Context(), gen.ExtendProviderCooldownParams{Host: "fixture", UntilMs: ms}))
	}
	ms, err := q.ProviderCooldown(t.Context(), "fixture")
	require.NoError(t, err)
	require.EqualValues(t, 200, ms)
}

func TestAutomationObservedWorkflowUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101042423858))
	forkExec(t, db, "INSERT INTO automation_sources(stream,cursor) VALUES('fixture@team','current')")
	forkExec(t, db, "INSERT INTO automation_events(stream,identity,payload) VALUES('fixture@team','1','{}')")
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_events WHERE identity='1' AND release_at='' AND branch_digest=''", 1)
	forkCount(t, db, "SELECT count(*) FROM automation_sources WHERE cursor='current'", 1)
}

func TestAutomationObservedWorkflowRollback(t *testing.T) {
	const version = 20270101050641095
	for _, state := range []string{"deferred", "pending branch match"} {
		t.Run(state, func(t *testing.T) {
			db := openForkBaselineTestDB(t)
			require.NoError(t, goose.UpTo(db, "migrations", version))
			forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,approval_mode,rrule_text,timezone,next_run_at,created_at,updated_at,event_trigger)
				VALUES('subscriber','standalone','Inbox','report','worker','codex','default','','',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,
				'{"kind":"event","source":"github.workflow.completed","scope":"host","match":"all"}')`)
			forkExec(t, db, `INSERT INTO automation_events(stream,identity,payload) VALUES('github.workflow.completed@host','121/1','{}')`)
			forkExec(t, db, `INSERT INTO automation_checks(automation_id,revision,event_seq,checked_at,baseline)
				SELECT 'subscriber',1,seq,CURRENT_TIMESTAMP,? FROM automation_events`, state == "deferred")
			if state == "deferred" {
				forkExec(t, db, "UPDATE automation_events SET release_at='2026-02-01T12:01:00.000000000Z'")
			} else {
				forkExec(t, db, "UPDATE automation_events SET branch_digest='digest'")
			}
			require.ErrorContains(t, goose.Down(db, "migrations"), "CHECK constraint failed")
			forkCount(t, db, "SELECT count(*) FROM automation_events WHERE release_at<>'' OR branch_digest<>''", 1)

			if state == "deferred" {
				// An attempt can also outlive all its checks after a deletion.
				forkExec(t, db, `INSERT INTO automation_events(stream,identity,payload,release_at)
					SELECT stream,'122/1',payload,release_at FROM automation_events`)
				forkExec(t, db, "UPDATE automations SET enabled=FALSE, revision=2")
				st := store.NewStore(db, db)
				match := func(domain.AutomationID, domain.AutomationTrigger, domain.AutomationEvent) (string, domain.AutomationRunID) {
					t.Fatal("attempt for retired stream reached the matcher")
					return "", ""
				}
				require.NoError(t, st.MatchAutomationEvents(t.Context(), time.Now(), 10, 10, match))
				forkCount(t, db, "SELECT count(*) FROM automation_events WHERE release_at<>''", 0)
				forkCount(t, db, "SELECT count(*) FROM automation_checks WHERE reason='paused' AND revision=1 AND run_id=''", 1)
			} else {
				forkExec(t, db, "UPDATE automation_checks SET reason='filter'")
			}
			require.NoError(t, goose.Down(db, "migrations"))
			forkCount(t, db, "SELECT count(*) FROM pragma_table_info('automation_events') WHERE name IN ('release_at','branch_digest')", 0)
			require.NoError(t, goose.UpTo(db, "migrations", version))
			forkCount(t, db, "SELECT count(*) FROM automation_events WHERE identity='121/1' AND release_at='' AND branch_digest=''", 1)
		})
	}
}

func TestAutomationCompactionUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	const before = 20270101050641095
	require.NoError(t, goose.UpTo(db, "migrations", before))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at,continue_conversation,checkpoint_name,approval_mode,use_memories,memory_scope)
        VALUES('a','standalone','Daily','work','worker','codex','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,'state.txt','default',1,'host')`)
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE continue_conversation AND NOT compact_after_success AND use_memories AND checkpoint_name='state.txt'", 1)
	require.NoError(t, goose.DownTo(db, "migrations", before))
	require.NoError(t, migrate(db))
	_, err := db.Exec("UPDATE automations SET revision=2,continue_conversation=0,compact_after_success=1")
	require.Error(t, err)
	forkExec(t, db, "UPDATE automations SET revision=2,compact_after_success=1")
	forkExec(t, db, "UPDATE automations SET revision=3,compact_after_success=0")
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE compact_after_success AND revision=2 AND use_memories AND approval_mode='default'", 1)
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE NOT compact_after_success AND continue_conversation", 2)
	require.Error(t, goose.DownTo(db, "migrations", before))
}

func TestAOMergeUpgradeDoesNotAttributePriorMerges(t *testing.T) {
	db := openForkBaselineTestDB(t)
	require.NoError(t, goose.UpTo(db, "migrations", 20270101092651726))
	forkCount(t, db, "SELECT count(*) FROM sqlite_schema WHERE type='table' AND name='ao_merge_actions'", 0)
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	forkSession(t, db, "worker", "codex", 1)
	forkExec(t, db, "INSERT INTO pr(url,session_id,number,pr_state,review_decision,ci_state,mergeability,updated_at) VALUES('https://github.com/acme/widgets/pull/1','worker',1,'merged','approved','passing','mergeable',CURRENT_TIMESTAMP)")
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM ao_merge_actions", 0)
	forkCount(t, db, "SELECT count(*) FROM ao_merge_events", 0)
	forkCount(t, db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
}

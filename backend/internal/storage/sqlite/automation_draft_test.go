package sqlite

import (
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestAutomationDraftGrantUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	const before = 20270101055646623
	require.NoError(t, goose.UpTo(db, "migrations", before))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at,approval_mode,use_memories,memory_scope)
 VALUES('a','standalone','Daily','work','worker','codex','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'default',1,'host')`)
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_versions WHERE draft_grant='' AND project_id='' AND use_memories AND memory_scope='host'", 1)
	require.NoError(t, goose.DownTo(db, "migrations", before))
	require.NoError(t, migrate(db))
	forkExec(t, db, `UPDATE automations SET revision=2,draft_grant='{"laneId":"chosen"}'`)
	forkExec(t, db, `UPDATE automations SET revision=3,draft_grant=''`)
	forkCount(t, db, `SELECT count(*) FROM automation_versions WHERE revision=2 AND draft_grant='{"laneId":"chosen"}'`, 1)
	forkExec(t, db, `INSERT INTO automation_draft_receipts VALUES('host','a',2,'first','first','s','p','chosen','key','hash','item',CURRENT_TIMESTAMP)`)
	for _, stmt := range []string{"DELETE FROM automation_draft_receipts", "UPDATE automation_draft_receipts SET session_id='other'"} {
		_, err := db.Exec(stmt)
		require.ErrorContains(t, err, "immutable")
	}
	require.Error(t, goose.DownTo(db, "migrations", before))
}

func TestAutomationDraftAliasUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	const before = 20270101062609203
	require.NoError(t, goose.UpTo(db, "migrations", before))
	forkExec(t, db, `INSERT INTO automation_draft_receipts VALUES('host','a',2,'first','first','s','p','chosen','key','hash','item',CURRENT_TIMESTAMP)`)
	require.NoError(t, migrate(db))
	require.NoError(t, goose.DownTo(db, "migrations", before))
	require.NoError(t, migrate(db))
	forkExec(t, db, `INSERT INTO automation_draft_aliases VALUES('first','second','item')`)
	for _, stmt := range []string{"DELETE FROM automation_draft_aliases", "UPDATE automation_draft_aliases SET request_id='other'"} {
		_, err := db.Exec(stmt)
		require.ErrorContains(t, err, "immutable")
	}
	require.Error(t, goose.DownTo(db, "migrations", before))
	forkCount(t, db, "SELECT count(*) FROM automation_draft_aliases WHERE request_id='second' AND item_id='item'", 1)
}

func TestAutomationDraftRefusalUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	const before = 20270101072118858
	require.NoError(t, goose.UpTo(db, "migrations", before))
	forkExec(t, db, `INSERT INTO automation_draft_receipts VALUES('host','a',2,'first','first','s','p','chosen','key','hash','item',CURRENT_TIMESTAMP)`)
	require.NoError(t, migrate(db))
	forkCount(t, db, "SELECT count(*) FROM automation_draft_refusals", 0)
	require.NoError(t, goose.DownTo(db, "migrations", before))
	require.NoError(t, migrate(db))
	forkExec(t, db, `INSERT INTO automation_draft_refusals VALUES('item',CURRENT_TIMESTAMP)`)
	require.Error(t, goose.DownTo(db, "migrations", before))
}

func TestAutomationPendingGrantUpgrade(t *testing.T) {
	db := openForkBaselineTestDB(t)
	const before = 20270101064627443
	require.NoError(t, goose.UpTo(db, "migrations", before))
	forkExec(t, db, `INSERT INTO automations(id,target,display_name,prompt,kind,harness,rrule_text,timezone,next_run_at,created_at,updated_at,approval_mode,draft_grant)
 VALUES('a','standalone','Daily','work','worker','codex','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,'default','{"laneId":"chosen"}')`)
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone)
 VALUES('queued','a',CURRENT_TIMESTAMP,'pending',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,TRUE)`)
	require.NoError(t, migrate(db))
	forkCount(t, db, `SELECT count(*) FROM automation_runs WHERE mark_pending_override IS NULL AND revision=1`, 1)
	require.NoError(t, goose.DownTo(db, "migrations", before))
	require.NoError(t, migrate(db))
	forkExec(t, db, `UPDATE automation_runs SET mark_pending_override=FALSE`)
	require.Error(t, goose.DownTo(db, "migrations", before))
	forkCount(t, db, `SELECT count(*) FROM automation_runs WHERE mark_pending_override=FALSE`, 1)
}

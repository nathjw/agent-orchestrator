package sqlite

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
)

func TestAutomationUpgradeWorkspaceCleanup(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db := openForkBaselineTestDBIn(t, root)
	require.NoError(t, goose.UpTo(db, "migrations", 20261231135613645))
	forkExec(t, db, "INSERT INTO projects(id,path,registered_at) VALUES('p','/repo',CURRENT_TIMESTAMP)")
	const insert = `INSERT INTO automations(id,target,project_id,display_name,prompt,kind,harness,account_id,model,effort,rrule_text,timezone,next_run_at,created_at,updated_at,automation_worker)
 VALUES(?,?,?,'Daily','clean','worker','claude-code','claude-api-retired','m','low','FREQ=DAILY','UTC',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1)`
	forkExec(t, db, insert, "a", "standalone", nil)
	forkExec(t, db, insert, "b", "worktree", "p")
	forkExec(t, db, `INSERT INTO automation_runs(id,automation_id,scheduled_for,status,created_at,updated_at,revision,standalone,worktree_project_id,repository_pins)
 VALUES('done','a',1,'completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'',''),
 ('unsafe','a',2,'completed',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,1,'',''),
 ('live','b',1,'running',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'p','[{"relativePath":".","sha":"pinned"}]'),
 ('partial','b',2,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'p',''),
 ('unverified','b',3,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'p','')`)
	ws, err := scratch.New(scratch.Options{ManagedRoot: filepath.Join(root, "automation-workers")})
	require.NoError(t, err)
	gone, err := ws.CreateInvocation("scratch")
	require.NoError(t, err)
	require.NoError(t, ws.DestroyInvocation(ctx, gone))
	created := time.Now().UTC().Truncate(time.Microsecond)
	run := domain.AutomationRunID("live")
	owner, err := gitworktree.ReserveAutomation(filepath.Join(root, "automation-worktrees"), domain.SessionRecord{ID: "owned", ProjectID: "p", AutomationRunID: &run, CreatedAt: created})
	require.NoError(t, err)
	// A reservation can predate both pinning and workspace publication.
	partialID := domain.AutomationRunID("partial")
	partial, err := gitworktree.ReserveAutomation(filepath.Join(root, "automation-worktrees"), domain.SessionRecord{ID: "partial", ProjectID: "p", AutomationRunID: &partialID, CreatedAt: created})
	require.NoError(t, err)
	require.NoError(t, os.Mkdir(filepath.Join(partial, "git-0"), 0700))

	unverifiedID := domain.AutomationRunID("unverified")
	unverified, err := gitworktree.ReserveAutomation(filepath.Join(root, "automation-worktrees"), domain.SessionRecord{ID: "unverified", ProjectID: "p", AutomationRunID: &unverifiedID, CreatedAt: created})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(unverified, "owner"), []byte("wrong"), 0600))

	// Only the private registration and its backlinks are consulted on removal.
	checkout, repo := filepath.Join(owner, "checkout"), filepath.Join(owner, "git-0")
	registration := filepath.Join(repo, "worktrees", "checkout")
	require.NoError(t, os.MkdirAll(registration, 0700))
	require.NoError(t, os.MkdirAll(checkout, 0700))
	gitfile := filepath.Join(checkout, ".git")
	require.NoError(t, os.WriteFile(gitfile, []byte("gitdir: "+filepath.ToSlash(registration)+"\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(registration, "gitdir"), []byte(filepath.ToSlash(gitfile)+"\n"), 0600))
	marker := filepath.Join(repo, "ao-registration")
	require.NoError(t, os.WriteFile(marker, []byte("wrong"), 0600))
	const seed = `INSERT INTO sessions(id,project_id,num,kind,harness,session_mode,workspace_path,activity_last_at,created_at,updated_at,task_type,automation_worker,automation_run_id,auto_inject_ci,auto_inject_review,is_terminated,cleanup_generation)
 VALUES(?,?,(SELECT count(*)+1 FROM sessions),'worker','claude-code','chat',?,CURRENT_TIMESTAMP,?,CURRENT_TIMESTAMP,'planning',1,?,0,0,?,3)`
	forkExec(t, db, seed, "owned", "p", checkout, created, "live", false)
	forkExec(t, db, seed, "scratch", nil, gone.Path, created, "done", true)
	forkExec(t, db, `UPDATE automation_runs SET session_id=CASE id WHEN 'live' THEN 'owned' ELSE 'scratch' END WHERE id IN ('live','done')`)
	forkExec(t, db, seed, "partial", "p", "", created, "partial", false)
	forkExec(t, db, seed, "unverified", "p", "", created, "unverified", false)
	forkExec(t, db, `INSERT INTO session_artifacts(id,session_id,path,created_at) VALUES('saved','unverified','notes',CURRENT_TIMESTAMP)`)
	// Matching the session prefix is insufficient outside the managed root.
	userDir := filepath.Join(t.TempDir(), "foreign-files")
	require.NoError(t, os.Mkdir(userDir, 0700))
	sentinel := filepath.Join(userDir, "notes")
	require.NoError(t, os.WriteFile(sentinel, []byte("keep"), 0600))
	forkExec(t, db, seed, "foreign", nil, userDir, created, "unsafe", true)
	forkExec(t, db, `UPDATE automation_runs SET session_id='foreign' WHERE id='unsafe'`)
	open := func() (*Store, *sessionmanager.Manager) {
		st, err := Open(root)
		require.NoError(t, err)
		t.Cleanup(func() { _ = st.Close() })
		return st, sessionmanager.New(sessionmanager.Deps{Store: st, DataDir: root, Clock: time.Now})
	}
	// The previous worker saved a turn with no workspace override when
	// its final database write failed. Only the ownership fields matter.
	recovery := filepath.Join(root, fmt.Sprintf("automation-recovery-%x.json", sha256.Sum256([]byte(run))))
	const validTurn = `{"SessionID":"owned","RunID":"live","WorkspacePath":"","Turn":{"id":"live","sessionId":"owned","answer":"uncommitted"}}`
	require.NoError(t, os.WriteFile(recovery, []byte(validTurn), 0600))
	require.NoError(t, goose.UpTo(db, "migrations", 20261231141726352))
	forkCount(t, db, "SELECT count(*) FROM automation_runs", 0)
	forkCount(t, db, "SELECT count(*) FROM invocation_cleanup", 5)
	rec := domain.SessionRecord{ID: "owned", ProjectID: "p", CreatedAt: created, AutomationRunID: &run, AutomationInvocation: true, IsTerminated: true}
	rec.Metadata.WorkspacePath = checkout
	release := func() error { return purgeReservation(ctx, root, rec, `[{"relativePath":".","sha":"pinned"}]`, false) }
	require.ErrorIs(t, release(), gitworktree.ErrUnsafePath)
	require.DirExists(t, checkout)
	require.FileExists(t, recovery)
	require.NoError(t, os.WriteFile(marker, []byte("checkout"), 0600))
	for _, bad := range []string{
		strings.Replace(validTurn, `"RunID":"live"`, `"RunID":"other"`, 1),
		strings.Replace(validTurn, `"SessionID":"owned"`, `"SessionID":"foreign"`, 1),
		strings.Replace(validTurn, `"id":"live"`, `"id":"other"`, 1),
		strings.Replace(validTurn, `"sessionId":"owned"`, `"sessionId":"foreign"`, 1),
		strings.Replace(validTurn, `"WorkspacePath":""`, `"WorkspacePath":"override"`, 1),
	} {
		require.NoError(t, os.WriteFile(recovery, []byte(bad), 0600))
		require.ErrorIs(t, release(), domain.ErrSessionChanged)
		require.DirExists(t, checkout)
		require.FileExists(t, recovery)
	}
	require.NoError(t, os.WriteFile(recovery, []byte(validTurn), 0600))
	// A failed write after filesystem removal leaves the migration pending.
	forkExec(t, db, `CREATE TRIGGER lose_release BEFORE INSERT ON session_cleanup_facts WHEN NEW.session_id='owned' BEGIN SELECT RAISE(ABORT,'lost release'); END`)
	require.ErrorContains(t, migrate(db), "lost release")
	require.NoDirExists(t, owner)
	require.NoFileExists(t, recovery)
	forkCount(t, db, "SELECT count(*) FROM invocation_cleanup", 5)
	forkExec(t, db, "DROP TRIGGER lose_release")
	st, mgr := open()
	require.NoDirExists(t, partial)
	require.FileExists(t, sentinel)
	require.ErrorIs(t, mgr.DeleteSession(ctx, "foreign", false), sessionmanager.ErrWorkspaceNotReleased)
	forkCount(t, db, "SELECT count(*) FROM sqlite_schema WHERE name='invocation_cleanup'", 0)
	for _, id := range []domain.SessionID{"scratch", "partial", "owned"} {
		facts, found, err := st.GetSessionCleanupFacts(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
		require.EqualValues(t, 3, facts.SessionGeneration)
	}
	// Neither unpublished reservation has a path or worktree row. Only the
	// verified one can be released for retention or direct deletion.
	checkReservations := func(partialReleased bool) {
		t.Helper()
		require.DirExists(t, unverified)
		forkCount(t, db, "SELECT count(*) FROM session_artifacts WHERE session_id='unverified'", 1)
		facts, found, err := st.GetSessionCleanupFacts(ctx, "unverified")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, domain.DispositionFailed, facts.WorkspaceDisposition)
		require.EqualValues(t, 3, facts.SessionGeneration)
		released, err := st.ListReleasedArchivedSessions(ctx)
		require.NoError(t, err)
		var partialListed bool
		for _, row := range released {
			require.NotEqual(t, domain.SessionID("unverified"), row.ID)
			if row.ID == "partial" {
				partialListed = true
			}
		}
		require.Equal(t, partialReleased, partialListed)
	}
	checkReservations(true)
	for _, cleanup := range []bool{false, true} {
		require.ErrorIs(t, mgr.DeleteSession(ctx, "unverified", cleanup), sessionmanager.ErrWorkspaceNotReleased)
	}
	_, err = mgr.Cleanup(ctx, "p")
	require.NoError(t, err)
	checkReservations(true)
	require.NoError(t, mgr.DeleteSession(ctx, "scratch", false))
	require.NoError(t, mgr.DeleteSession(ctx, "partial", false))
	// Later files are unrelated, even if their names match a former receipt.
	require.NoError(t, os.WriteFile(recovery, []byte(validTurn), 0600))
	require.NoError(t, st.Close())
	st, mgr = open()
	require.NoError(t, mgr.ReconcileWorkspaceCleanup(ctx))
	checkReservations(false)
	require.FileExists(t, sentinel)
	require.FileExists(t, recovery)
	rec, found, err := st.GetSession(ctx, "owned")
	require.NoError(t, err)
	require.True(t, found && rec.IsTerminated && rec.AutomationInvocation)
	require.Nil(t, rec.AutomationRunID)
	require.NoError(t, mgr.DeleteSession(ctx, "owned", false))
	forkCount(t, db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
}

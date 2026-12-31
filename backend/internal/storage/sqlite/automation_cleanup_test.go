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
 ('live','b',1,'running',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'p','[{"relativePath":".","sha":"pinned"}]'),
 ('partial','b',2,'spawning',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP,1,0,'p','')`)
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
	forkExec(t, db, `UPDATE automation_runs SET session_id=CASE id WHEN 'live' THEN 'owned' ELSE 'scratch' END WHERE id<>'partial'`)
	forkExec(t, db, seed, "partial", "p", "", created, "partial", false)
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
	st, mgr := open()
	forkCount(t, db, "SELECT count(*) FROM automation_runs", 0)
	forkCount(t, db, "SELECT count(*) FROM invocation_cleanup", 3)
	err = mgr.ReconcileWorkspaceCleanup(ctx)
	require.ErrorIs(t, err, gitworktree.ErrUnsafePath)
	require.DirExists(t, checkout)
	require.FileExists(t, recovery)
	require.NoDirExists(t, partial)
	forkCount(t, db, "SELECT count(*) FROM invocation_cleanup", 1)
	require.NoError(t, mgr.DeleteSession(ctx, "partial", false))
	facts, found, readErr := st.GetSessionCleanupFacts(ctx, "scratch")
	require.NoError(t, readErr)
	require.True(t, found)
	require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
	require.EqualValues(t, 3, facts.SessionGeneration)
	require.NoError(t, mgr.DeleteSession(ctx, "scratch", false))
	require.ErrorIs(t, mgr.DeleteSession(ctx, "owned", false), sessionmanager.ErrWorkspaceNotReleased)
	require.NoError(t, st.Close())
	require.NoError(t, os.WriteFile(marker, []byte("checkout"), 0600))
	st, mgr = open()
	for _, bad := range []string{
		strings.Replace(validTurn, `"RunID":"live"`, `"RunID":"other"`, 1),
		strings.Replace(validTurn, `"SessionID":"owned"`, `"SessionID":"foreign"`, 1),
		strings.Replace(validTurn, `"id":"live"`, `"id":"other"`, 1),
		strings.Replace(validTurn, `"sessionId":"owned"`, `"sessionId":"foreign"`, 1),
		strings.Replace(validTurn, `"WorkspacePath":""`, `"WorkspacePath":"override"`, 1),
	} {
		require.NoError(t, os.WriteFile(recovery, []byte(bad), 0600))
		require.ErrorIs(t, mgr.ReconcileWorkspaceCleanup(ctx), domain.ErrSessionChanged)
		require.DirExists(t, checkout)
		require.FileExists(t, recovery)
	}
	require.NoError(t, os.WriteFile(recovery, []byte(validTurn), 0600))
	// Simulate losing the final receipt deletion after the facts committed.
	forkExec(t, db, `CREATE TRIGGER lose_release BEFORE DELETE ON invocation_cleanup BEGIN SELECT RAISE(ABORT,'lost release'); END`)
	require.ErrorContains(t, mgr.ReconcileWorkspaceCleanup(ctx), "lost release")
	require.NoDirExists(t, owner)
	require.NoFileExists(t, recovery)
	forkCount(t, db, "SELECT count(*) FROM invocation_cleanup", 1)
	forkExec(t, db, "DROP TRIGGER lose_release")
	require.NoError(t, mgr.ReconcileWorkspaceCleanup(ctx))
	forkCount(t, db, "SELECT count(*) FROM invocation_cleanup", 0)
	rec, found, err := st.GetSession(ctx, "owned")
	require.NoError(t, err)
	require.True(t, found && rec.IsTerminated && rec.AutomationInvocation)
	require.Nil(t, rec.AutomationRunID)
	require.NoError(t, mgr.DeleteSession(ctx, "owned", false))
	forkCount(t, db, "SELECT count(*) FROM pragma_foreign_key_check", 0)
}

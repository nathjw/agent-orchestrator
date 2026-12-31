package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type invocationFaults struct {
	*sqlite.Store
	capture     func(context.Context, domain.AutomationTurn) error
	publish     func(string) (bool, error)
	calls       atomic.Int32
	failRelease bool
	afterPin    func()
}

func (s *invocationFaults) PinAutomationRepositories(ctx context.Context, run domain.AutomationRunID, session domain.SessionID, pins []domain.AutomationRepository, now time.Time) error {
	err := s.Store.PinAutomationRepositories(ctx, run, session, pins, now)
	if err == nil && s.afterPin != nil {
		s.afterPin()
	}
	return err
}

func TestWorktreeAutomationArchiveDuringCheckout(t *testing.T) {
	ctx := t.Context()
	human := filepath.Join(t.TempDir(), "human")
	worktreeRemote(t, human)
	st := &invocationFaults{Store: sqlitetest.MustOpen(t)}
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: time.Now()}))
	svc, _ := st.worker(t.TempDir(), time.Now)
	input := standaloneInput()
	input.ProjectID, input.Target = "p", domain.AutomationWorktree
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	// The reservation and fetched pins are durable, but the worker has
	// not passed the final dispatch check or received a prompt.
	st.afterPin = func() {
		_, err := svc.Control(ctx, "archive", domain.AutomationControl{Action: domain.AutomationArchive, AutomationID: a.ID, ExpectedRevision: a.Revision})
		require.NoError(t, err)
	}
	require.ErrorContains(t, svc.Tick(ctx, a.NextRunAt), domain.ErrSessionChanged.Error())
	require.Zero(t, st.calls.Load())
	saved, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, saved.ArchivedAt)
	require.NotNil(t, saved.LatestRun)
	run := saved.LatestRun
	require.Equal(t, domain.AutomationRunFailed, run.Status)
	require.Equal(t, "provision", run.Stage)
	require.Len(t, run.Repositories, 1)
	require.NotNil(t, run.SessionID)
	facts, found, err := st.GetSessionCleanupFacts(ctx, *run.SessionID)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
}

func (s *invocationFaults) CaptureAutomationTurn(ctx context.Context, turn domain.AutomationTurn) error {
	if s.capture != nil {
		if err := s.capture(ctx, turn); err != nil {
			return err
		}
	}
	return s.Store.CaptureAutomationTurn(ctx, turn)
}

func (s *invocationFaults) SetSessionProvisionedWorkspace(ctx context.Context, id domain.SessionID, branch, path, repo string, now time.Time) (bool, error) {
	if s.publish != nil {
		return s.publish(path)
	}
	return s.Store.SetSessionProvisionedWorkspace(ctx, id, branch, path, repo, now)
}

func (s *invocationFaults) worker(root string, clock func() time.Time) (*automation.Service, *sessionmanager.Manager) {
	d := isolatedDriver{generate: func(context.Context, ports.ChatStartConfig, string) (string, error) {
		s.calls.Add(1)
		return "original answer", nil
	}}
	runtime := chat.New(chat.Options{Drivers: workerRegistry{driver: d}, Sessions: s.Store})
	mgr := sessionmanager.New(sessionmanager.Deps{DataDir: root, Store: s, Clock: clock, Chat: chatLauncher{svc: runtime}})
	return automation.New(automation.Deps{Store: s, Spawner: session.New(mgr, s.Store), Clock: clock, Profiles: standaloneProfiles}), mgr
}

func TestStandaloneAutomationCaptureRetry(t *testing.T) {
	for name, failures := range map[string]int{"transient": 1, "persistent": 2} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			st := &invocationFaults{Store: sqlitetest.MustOpen(t)}
			st.capture = func(context.Context, domain.AutomationTurn) error {
				if failures > 0 {
					failures--
					return errors.New("capture unavailable")
				}
				return nil
			}
			root := t.TempDir()
			svc, mgr := st.worker(root, time.Now)
			a, err := svc.Create(ctx, standaloneInput())
			require.NoError(t, err)
			require.NoError(t, svc.Tick(ctx, a.NextRunAt))
			rows, err := st.ListAllSessions(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			rec := rows[0]
			require.Eventually(t, func() bool { return !mgr.LaunchInFlight(rec.ID) }, 3*time.Second, time.Millisecond)
			restarted, _ := st.worker(root, time.Now)
			if failures > 0 {
				require.ErrorContains(t, restarted.Reconcile(ctx), "capture unavailable")
				d, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
				require.NoError(t, err)
				require.Equal(t, "capture", d.Run.Stage)
				require.Equal(t, domain.AutomationRunRunning, d.Run.Status)
				require.DirExists(t, rec.Metadata.WorkspacePath)
			}
			require.NoError(t, restarted.Reconcile(ctx))
			d, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, err)
			require.NotNil(t, d.Turn)
			require.Equal(t, "original answer", d.Turn.Answer)
			require.Equal(t, domain.AutomationRunCompleted, d.Run.Status)
			require.EqualValues(t, 1, st.calls.Load())
			require.NoDirExists(t, rec.Metadata.WorkspacePath)
			files, err := filepath.Glob(filepath.Join(root, "automation-recovery-*"))
			require.NoError(t, err)
			require.Empty(t, files)
		})
	}
}

func TestStandaloneAutomationShutdownDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	st := &invocationFaults{Store: sqlitetest.MustOpen(t)}
	writing := make(chan domain.AutomationTurn, 1)
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	st.capture = func(ctx context.Context, turn domain.AutomationTurn) error {
		writing <- turn
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	svc, mgr := st.worker(t.TempDir(), time.Now)
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	var turn domain.AutomationTurn
	select {
	case turn = <-writing:
	case <-time.After(3 * time.Second):
		t.Fatal("capture did not start")
	}
	cancel()
	deadline, done := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer done()
	err = mgr.WaitBackgroundWorkers(deadline)
	close(release)
	require.Eventually(t, func() bool { return !mgr.LaunchInFlight(turn.SessionID) }, 3*time.Second, time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.NoError(t, mgr.WaitBackgroundWorkers(t.Context()))
	d, err := svc.Detail(t.Context(), a.ID, turn.ID)
	require.NoError(t, err)
	require.NotNil(t, d.Turn)
	require.Equal(t, "original answer", d.Turn.Answer)
}

func TestStandaloneAutomationWorkspacePublication(t *testing.T) {
	for _, scenario := range []string{"write-error", "no-row", "dirty", "failure-time", "clock-skew"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			st := &invocationFaults{Store: sqlitetest.MustOpen(t)}
			root := t.TempDir()
			now := time.Now().UTC()
			clock := func() time.Time { return now }
			svc, _ := st.worker(root, clock)
			a, err := svc.Create(ctx, standaloneInput())
			require.NoError(t, err)
			now = a.NextRunAt.Add(5 * time.Second)
			started := now
			var path string
			st.publish = func(dir string) (bool, error) {
				path = dir
				now = now.Add(8 * time.Second)
				if scenario == "clock-skew" {
					now = started.Add(-time.Second)
				}
				if scenario == "dirty" {
					require.NoError(t, os.WriteFile(filepath.Join(dir, "keep"), []byte("preserve"), 0600))
				}
				if scenario == "no-row" {
					return false, nil
				}
				return false, errors.New("publication unavailable")
			}
			require.Error(t, svc.Tick(ctx, a.NextRunAt))
			require.NotEmpty(t, path)
			require.Zero(t, st.calls.Load())
			rows, err := st.ListAllSessions(ctx)
			require.NoError(t, err)
			require.Len(t, rows, 1)
			d, err := svc.Detail(ctx, a.ID, *rows[0].AutomationRunID)
			require.NoError(t, err)
			if scenario == "dirty" {
				require.FileExists(t, filepath.Join(path, "keep"))
				require.Equal(t, "cleanup", d.Run.Stage)
				require.Nil(t, d.Run.FinishedAt)
				restarted, _ := st.worker(root, clock)
				require.Error(t, restarted.Reconcile(ctx))
				require.NoError(t, os.Remove(filepath.Join(path, "keep")))
				require.NoError(t, restarted.Reconcile(ctx))
				require.NoDirExists(t, path)
				return
			}
			require.Equal(t, domain.AutomationRunFailed, d.Run.Status)
			require.NotNil(t, d.Turn)
			if scenario == "failure-time" || scenario == "clock-skew" {
				want := now
				if want.Before(started) {
					want = started
				}
				require.Equal(t, started, d.Turn.StartedAt)
				require.Equal(t, want, d.Turn.FinishedAt)
				require.Equal(t, want, *d.Run.FinishedAt)
			}
			require.NoDirExists(t, path)
		})
	}
}

func (s *invocationFaults) UpsertSessionCleanupFacts(ctx context.Context, facts domain.SessionCleanupRecord) error {
	if s.failRelease && facts.WorkspaceDisposition == domain.DispositionRemoved {
		return errors.New("cleanup facts unavailable")
	}
	return s.Store.UpsertSessionCleanupFacts(ctx, facts)
}

type capturedCleanupCandidates struct {
	*sqlite.Store
	ids []domain.SessionID
}

func (s capturedCleanupCandidates) ListTerminalCleanupCandidates(context.Context, time.Time) ([]domain.SessionID, error) {
	return s.ids, nil
}

func TestWorktreeAutomationReleaseRetry(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	human := filepath.Join(t.TempDir(), "human")
	worktreeRemote(t, human)
	st := &invocationFaults{Store: sqlitetest.MustOpen(t), failRelease: true}
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: time.Now()}))
	svc, mgr := st.worker(root, time.Now)
	input := standaloneInput()
	input.ProjectID, input.Target = "p", domain.AutomationWorktree
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	rows, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	rec := rows[0]
	require.Eventually(t, func() bool { return !mgr.LaunchInFlight(rec.ID) }, 3*time.Second, time.Millisecond)
	// Pause the ordinary sweep after selection, before the scheduler
	// reclaims the private worktree and records its release.
	_, err = mgr.Kill(ctx, rec.ID)
	require.NoError(t, err)
	ids, err := st.ListTerminalCleanupCandidates(ctx, time.Now())
	require.NoError(t, err)
	require.Equal(t, []domain.SessionID{rec.ID}, ids)
	require.DirExists(t, rec.Metadata.WorkspacePath)
	ordinary, err := gitworktree.New(gitworktree.Options{
		ManagedRoot:  filepath.Join(root, "worktrees"),
		RepoResolver: gitworktree.StaticRepoResolver{"p": human},
	})
	require.NoError(t, err)
	sweep := sessionmanager.New(sessionmanager.Deps{DataDir: root, Store: capturedCleanupCandidates{st.Store, ids}, Workspace: ordinary})

	require.ErrorContains(t, svc.Reconcile(ctx), "cleanup facts unavailable")
	require.NoDirExists(t, rec.Metadata.WorkspacePath)
	// An absent checkout is not a release receipt. The scheduler still owns
	// the retry and the ordinary sweep must leave the facts untouched.
	require.NoError(t, sweep.ReconcileWorkspaceCleanup(ctx))
	_, recorded, err := st.GetSessionCleanupFacts(ctx, rec.ID)
	require.NoError(t, err)
	require.False(t, recorded)
	detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, "cleanup", detail.Run.Stage)
	require.Equal(t, domain.AutomationRunRunning, detail.Run.Status)
	st.failRelease = false
	restarted, manager := st.worker(root, time.Now)
	require.NoError(t, restarted.Reconcile(ctx))
	facts, ok, err := st.GetSessionCleanupFacts(ctx, rec.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, rec.CleanupGeneration, facts.SessionGeneration)
	require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
	require.NoError(t, sweep.ReconcileWorkspaceCleanup(ctx))
	afterSweep, ok, err := st.GetSessionCleanupFacts(ctx, rec.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, facts, afterSweep)
	require.EqualValues(t, 1, st.calls.Load())
	require.NoError(t, manager.DeleteSession(ctx, rec.ID, false))
	after, err := restarted.Detail(ctx, a.ID, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCompleted, after.Run.Status)
	require.Equal(t, detail.Run.Repositories, after.Run.Repositories)
}

func TestWorktreeAutomationStopBeforeLaunchRegistration(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	base := filepath.Join(root, "automation-worktrees")
	require.NoError(t, os.Mkdir(base, 0700))
	human := filepath.Join(t.TempDir(), "human")
	worktreeRemote(t, human)
	st := &workerStore{Store: sqlitetest.MustOpen(t)}
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: time.Now()}))
	var calls atomic.Int32
	driver := isolatedDriver{generate: func(context.Context, ports.ChatStartConfig, string) (string, error) {
		calls.Add(1)
		return "unexpected", nil
	}}
	runtime := chat.New(chat.Options{Drivers: workerRegistry{driver: driver}, Sessions: st.Store})
	mgr := sessionmanager.New(sessionmanager.Deps{DataDir: root, Store: st, Chat: chatLauncher{svc: runtime}})
	svc := automation.New(automation.Deps{Store: st.Store, Spawner: session.New(mgr, st.Store), Profiles: standaloneProfiles})
	input := standaloneInput()
	input.ProjectID, input.Target = "p", domain.AutomationWorktree
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	var stopped bool
	// Block the return from the committed reservation until Stop has
	// confirmed termination and reclaimed the still-absent directory.
	st.afterInsert = func(id domain.SessionID) {
		require.False(t, mgr.LaunchInFlight(id))
		rec, found, err := st.GetSession(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		stop, err := svc.Control(ctx, "stop", domain.AutomationControl{Action: domain.AutomationStop, AutomationID: a.ID, ExpectedRevision: a.Revision, RunID: *rec.AutomationRunID, ExpectedAttempt: new(int64(1))})
		require.NoError(t, err)
		require.Equal(t, domain.AutomationRunCancelled, stop.Run.Status)
		facts, found, err := st.GetSessionCleanupFacts(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
		stopped = true
	}
	require.Error(t, svc.Tick(ctx, a.NextRunAt))
	require.True(t, stopped)
	require.Zero(t, calls.Load())
	entries, err := os.ReadDir(base)
	require.NoError(t, err)
	require.Empty(t, entries)
}

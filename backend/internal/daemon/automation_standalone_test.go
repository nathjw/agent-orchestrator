package daemon

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	automationobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func standaloneProfiles(context.Context) []domain.AutomationProfile {
	return []domain.AutomationProfile{{AccountID: "explicit", Harness: domain.HarnessCodex, Model: "model", Efforts: []string{"low"}}}
}

func standaloneInput() automation.CreateInput {
	return automation.CreateInput{Target: domain.AutomationStandalone, RequestID: "request", DisplayName: "Daily", Prompt: workerTask, Kind: domain.KindWorker, Harness: domain.HarnessCodex, AccountID: "explicit", Model: "model", Effort: "low", RRule: "FREQ=MINUTELY", Timezone: "UTC"}
}

func standaloneSessions(st *sqlite.Store, root string, d isolatedDriver) *session.Service {
	runtime := chat.New(chat.Options{Drivers: workerRegistry{driver: ordinaryDriver{}}, AutomationDrivers: map[domain.AgentHarness]ports.AutomationChatDriver{domain.HarnessCodex: d}, Sessions: st})
	mgr := sessionmanager.New(sessionmanager.Deps{DataDir: root, Store: st, Chat: chatLauncher{svc: runtime}})
	return session.New(mgr, st)
}

func waitWorker(t *testing.T, svc *session.Service, id domain.SessionID) {
	t.Helper()
	require.Eventually(t, func() bool { return !svc.LaunchInFlight(id) }, 3*time.Second, time.Millisecond)
}

// Use daemon startup reconciliation and the immediate observer tick with two
// due minutes. Only the observer advances the scheduler, with accelerated polling.
func TestStandaloneAutomationDaemon(t *testing.T) {
	t.Setenv("GH_TOKEN", "forbidden")
	t.Setenv("AO_SESSION_ID", "must-not-inherit")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	defer st.Close()
	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-2 * time.Minute)
	svc := automation.New(automation.Deps{Store: st, Clock: func() time.Time { return start }, Profiles: standaloneProfiles})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.Equal(t, now.Add(-time.Minute), a.NextRunAt)
	launch := make(chan ports.ChatStartConfig, 4)
	release := make(chan string)
	sessions := standaloneSessions(st, root, isolatedDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, input string) (string, error) {
		launch <- c
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case answer := <-release:
			return answer, nil
		}
	}})
	scheduler, done := startAutomations(ctx, st, sessions, automationobserver.Config{Logger: slog.Default(), Tick: 10 * time.Millisecond, Clock: func() time.Time { return now }}, nil, standaloneProfiles)
	defer func() { cancel(); <-done }()
	var first ports.ChatStartConfig
	for i := range 2 {
		var c ports.ChatStartConfig
		select {
		case c = <-launch:
		case <-time.After(3 * time.Second):
			t.Fatal("scheduled worker did not start")
		}
		require.True(t, c.Ephemeral && c.ProviderIDsScoped && c.DisableTools && c.DisableNetwork && c.ReadOnly)
		require.Equal(t, "explicit", c.AutomationAccountID)
		require.Equal(t, "model", c.Model)
		require.Equal(t, "low", c.Effort)
		require.Empty(t, c.MCPServers)
		require.Empty(t, c.AdditionalDirectories)
		require.Nil(t, c.PrepareEnv)
		for _, value := range c.Env {
			require.Equal(t, c.WorkspacePath, value)
		}
		entries, err := os.ReadDir(c.WorkspacePath)
		require.NoError(t, err)
		require.Empty(t, entries)
		rec, found, err := st.GetSession(ctx, c.SessionID)
		require.NoError(t, err)
		require.True(t, found && rec.AutomationWorker && rec.AutomationLaunchCompleted)
		require.Empty(t, rec.ProjectID)
		require.Empty(t, rec.WorkflowRef)
		require.Empty(t, rec.TaskLifecycle)
		require.Empty(t, rec.Metadata.ProviderConversationID)
		require.False(t, rec.UseMemories || rec.AutoMergeEnabled || rec.AutoReviewEnabled || rec.AutoInjectCI || rec.AutoInjectReview)
		actor := caller.WithAutomationIdentity(ctx, string(rec.ID), "", rec.CreatedAt.UTC().Format(time.RFC3339Nano), string(*rec.AutomationRunID))
		require.Error(t, sessions.CheckAgentRoute(actor, "GET", "/api/v1/projects/p/work-queue"))
		if i == 0 {
			first = c
			require.NoError(t, os.WriteFile(filepath.Join(rec.Metadata.ArtifactDir, "result.txt"), []byte("report"), 0600))
			_, err = sessions.PresentArtifacts(actor, rec.ID, domain.ArtifactPresentInput{Paths: []string{"result.txt"}})
			require.NoError(t, err)
			replay, err := scheduler.Create(ctx, standaloneInput())
			require.NoError(t, err)
			require.Equal(t, a.ID, replay.ID)
			require.Empty(t, launch)
		} else {
			require.NotEqual(t, first.SessionID, c.SessionID)
			require.NotEqual(t, first.WorkspacePath, c.WorkspacePath)
			require.NotEqual(t, first.ProviderScopeID, c.ProviderScopeID)
			require.NoDirExists(t, first.WorkspacePath)
		}
		release <- strings.Repeat("文", 6000)
		require.Eventually(t, func() bool {
			run, ok, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
			return err == nil && ok && run.Status == domain.AutomationRunCompleted
		}, 3*time.Second, 5*time.Millisecond)
		detail, err := scheduler.Detail(ctx, a.ID, *rec.AutomationRunID)
		require.NoError(t, err)
		require.NotNil(t, detail.Turn)
		require.True(t, detail.Turn.Truncated)
		require.LessOrEqual(t, len(detail.Turn.Answer), 16<<10)
		require.Contains(t, detail.Brief, "summarize")
		if i == 0 {
			require.Len(t, detail.Turn.Artifacts, 1)
		} else {
			require.Empty(t, detail.Turn.Artifacts)
		}
		require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
		require.NoDirExists(t, c.WorkspacePath)
		if i == 0 {
			require.FileExists(t, filepath.Join(rec.Metadata.ArtifactDir, "result.txt"))
		}
	}
	projects, err := st.ListProjects(ctx)
	require.NoError(t, err)
	require.Empty(t, projects)
	rows, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 2)
}

func TestStandaloneAutomationRecovery(t *testing.T) {
	for _, scenario := range []string{"preflight", "interrupted", "crash", "failed", "dirty", "unconfirmed"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			st := sqlitetest.MustOpen(t)
			now := time.Now().UTC().Truncate(time.Minute)
			launch := make(chan ports.ChatStartConfig, 1)
			release := make(chan struct{})
			driver := isolatedDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, _ string) (string, error) {
				launch <- c
				select {
				case <-ctx.Done():
					return "late answer", nil
				case <-release:
				}
				if scenario == "failed" {
					return "invalid", errors.New("failure")
				}
				return "final", nil
			}}
			if scenario == "preflight" {
				driver.unavailable = errors.New("missing credential")
			}
			sessions := standaloneSessions(st, root, driver)
			svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Clock: func() time.Time { return now }, Profiles: standaloneProfiles})
			a, err := svc.Create(ctx, standaloneInput())
			require.NoError(t, err)
			now = a.NextRunAt
			err = svc.Tick(ctx, now)
			if scenario == "preflight" {
				require.Error(t, err)
				page, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				require.Equal(t, "spawn", page.Items[0].Stage)
				require.Equal(t, domain.AutomationRunFailed, page.Items[0].Status)
				require.Nil(t, page.Items[0].SessionID)
				return
			}
			require.NoError(t, err)
			var c ports.ChatStartConfig
			select {
			case c = <-launch:
			case <-time.After(3 * time.Second):
				t.Fatal("worker missing")
			}
			rec, err := sessions.GetRecord(ctx, c.SessionID)
			require.NoError(t, err)
			if scenario == "interrupted" {
				_, err := sessions.Kill(ctx, c.SessionID)
				require.NoError(t, err)
			} else {
				close(release)
			}
			waitWorker(t, sessions, c.SessionID)
			if scenario == "crash" {
				idle, err := sessions.GetRecord(ctx, c.SessionID)
				require.NoError(t, err)
				require.False(t, idle.IsTerminated)
				require.DirExists(t, c.WorkspacePath)
			}
			if scenario == "dirty" {
				require.NoError(t, os.WriteFile(filepath.Join(c.WorkspacePath, "foreign"), []byte("keep"), 0600))
			}
			var owner automation.SessionSpawner = standaloneSessions(st, root, driver)
			if scenario == "unconfirmed" {
				owner = unconfirmedOwner{sessions}
			}
			restarted := automation.New(automation.Deps{Store: st, Spawner: owner, Clock: func() time.Time { return now }, Profiles: standaloneProfiles})
			err = restarted.Reconcile(ctx)
			detail, readErr := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, readErr)
			require.NotNil(t, detail.Turn)
			if scenario == "dirty" || scenario == "unconfirmed" {
				require.Error(t, err)
				require.Equal(t, domain.AutomationRunRunning, detail.Run.Status)
				require.DirExists(t, c.WorkspacePath)
				require.Error(t, restarted.Tick(ctx, now.Add(5*time.Minute)))
				require.Empty(t, launch)
				return
			}
			require.NoError(t, err)
			require.NoDirExists(t, c.WorkspacePath)
			if scenario == "crash" {
				require.Equal(t, "completed", detail.Turn.Outcome)
				require.Equal(t, "final", detail.Turn.Answer)
				require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
			} else {
				require.Equal(t, domain.AutomationRunFailed, detail.Run.Status)
				require.Empty(t, detail.Turn.Answer)
				if scenario == "interrupted" {
					require.Equal(t, "cancelled", detail.Turn.Outcome)
				} else {
					require.Equal(t, "failed", detail.Turn.Outcome)
				}
			}
		})
	}
}

type unconfirmedOwner struct{ *session.Service }

func (unconfirmedOwner) Kill(context.Context, domain.SessionID) (bool, error) { return false, nil }

// Manually stop at the boundary between Spawn and MarkRunning. Recovery must
// leave a live launch alone, then adopt its receipt from the same claim.
func TestStandaloneAutomationSlowLeaseAndAdoption(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st := sqlitetest.MustOpen(t)
	release := make(chan struct{})
	started := make(chan struct{})
	sessions := standaloneSessions(st, root, isolatedDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		close(started)
		select {
		case <-release:
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	now := time.Now().UTC().Truncate(time.Minute)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Clock: func() time.Time { return now }, Profiles: standaloneProfiles})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	now = a.NextRunAt
	require.NoError(t, svc.Reconcile(ctx))
	run, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(2*time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	v, allowed, err := st.GetAutomationDispatch(ctx, run.ID)
	require.NoError(t, err)
	require.True(t, allowed)
	worker, _, _, err := sessions.Spawn(ctx, automation.WorkerConfig(v, run))
	require.NoError(t, err)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("not launched")
	}
	now = now.Add(12 * time.Minute)
	require.NoError(t, svc.Tick(ctx, now))
	page, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, page.Items, 4)
	require.Equal(t, domain.AutomationRunSpawning, page.Items[3].Status)
	require.True(t, sessions.LaunchInFlight(worker.ID))
	close(release)
	waitWorker(t, sessions, worker.ID)
	fresh := automation.New(automation.Deps{Store: st, Spawner: standaloneSessions(st, root, isolatedDriver{}), Clock: func() time.Time { return now }, Profiles: standaloneProfiles})
	require.NoError(t, fresh.Reconcile(ctx))
	detail, err := fresh.Detail(ctx, a.ID, run.ID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
	require.Equal(t, "done", detail.Turn.Answer)
	require.Equal(t, worker.ID, *detail.Run.SessionID)
	require.NoDirExists(t, worker.Metadata.WorkspacePath)
}

func TestStandaloneAutomationTerminationIsNotSuccess(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	now := time.Now().UTC()
	svc := automation.New(automation.Deps{Store: st, Spawner: standaloneSessions(st, t.TempDir(), isolatedDriver{}), Clock: func() time.Time { return now }, Profiles: standaloneProfiles})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	now = a.NextRunAt
	require.NoError(t, svc.Reconcile(ctx))
	run, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{AutomationWorker: true, AutomationRunID: &run.ID, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Harness: a.Harness, CreatedAt: now, UpdatedAt: now, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, AutomationLaunchCompleted: true, IsTerminated: true, Metadata: domain.SessionMetadata{LatestAssistantUpdate: "unrelated"}})
	require.NoError(t, err)
	require.NoError(t, svc.Reconcile(ctx))
	d, err := svc.Detail(ctx, a.ID, run.ID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunFailed, d.Run.Status)
	require.Equal(t, "cancelled", d.Turn.Outcome)
	require.Empty(t, d.Turn.Answer)
	require.Equal(t, rec.ID, d.Turn.SessionID)
}

func TestStandaloneAutomationManualStopAndRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	st := sqlitetest.MustOpen(t)
	launched := make(chan ports.ChatStartConfig, 2)
	sessions := standaloneSessions(st, t.TempDir(), isolatedDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, input string) (string, error) {
		launched <- c
		<-ctx.Done()
		return "", ctx.Err()
	}})
	now := time.Now().UTC()
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Profiles: standaloneProfiles, Clock: func() time.Time { return now }})
	input := standaloneInput()
	input.Enabled = new(bool)
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	result, err := svc.Control(ctx, "manual", domain.AutomationControl{AutomationID: a.ID, ExpectedRevision: a.Revision, Action: domain.AutomationRunNow})
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, now))
	var cfg ports.ChatStartConfig
	select {
	case cfg = <-launched:
	case <-time.After(3 * time.Second):
		t.Fatal("manual run did not start")
	}
	cmd := domain.AutomationControl{Action: domain.AutomationStop, AutomationID: a.ID, ExpectedRevision: a.Revision, RunID: result.Run.ID, ExpectedAttempt: new(int64(1))}
	stopped, err := svc.Control(ctx, "stop", cmd)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCancelled, stopped.Run.Status)
	require.NoDirExists(t, cfg.WorkspacePath)
	d, err := svc.Detail(ctx, a.ID, result.Run.ID)
	require.NoError(t, err)
	require.NotNil(t, d.Turn)
	require.Equal(t, "cancelled", d.Turn.Outcome)
	require.Equal(t, cfg.SessionID, d.Turn.SessionID)
	cmd.Action = domain.AutomationRetryRun
	now = now.Add(time.Hour)
	retry, err := svc.Control(ctx, "retry", cmd)
	require.NoError(t, err)
	require.Equal(t, cfg.SessionID, retry.Run.RetryContext.PriorSessionID)
	require.Equal(t, "cancelled", retry.Run.RetryContext.PriorTurnOutcome)
	d, err = svc.Detail(ctx, a.ID, retry.Run.ID)
	require.NoError(t, err)
	require.Contains(t, d.Brief, string(cmd.RunID))
	require.Contains(t, d.Brief, result.Run.ScheduledFor.Format(time.RFC3339Nano))
	got, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, got.Enabled)
	require.Equal(t, a.NextRunAt, got.NextRunAt)
	require.Nil(t, got.LastRunAt)
}

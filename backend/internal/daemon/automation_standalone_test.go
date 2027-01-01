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

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	automationobserver "github.com/aoagents/agent-orchestrator/backend/internal/observe/automations"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

const workerTask = "summarize"

func standaloneInput() automation.CreateInput {
	return automation.CreateInput{Target: domain.AutomationStandalone, RequestID: "request", DisplayName: "Daily", Prompt: workerTask, Kind: domain.KindWorker, Harness: domain.HarnessCodex, ApprovalMode: domain.PermissionModeDefault, Model: "model", Effort: "low", RRule: "FREQ=MINUTELY", Timezone: "UTC"}
}

func standaloneSessions(st *sqlite.Store, root string, d scheduledDriver) *scheduledSessions {
	mgr, svc := scheduledManager(st, st, root, d, time.Now)
	return &scheduledSessions{session.New(mgr, st), mgr, svc}
}

type scheduledSessions struct {
	*session.Service
	manager *sessionmanager.Manager
	runtime *chat.Service
}

func waitTurn(t *testing.T, st *sqlite.Store, id domain.SessionID) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, ok, err := st.GetSession(t.Context(), id)
		if err != nil || !ok {
			return false
		}
		run, ok, err := st.GetAutomationRun(t.Context(), *rec.AutomationRunID)
		if err != nil || !ok {
			return false
		}
		turn, err := st.TurnByID(t.Context(), run.ChatTurnID)
		return err == nil && turn.State.Terminal()
	}, 3*time.Second, time.Millisecond)
}

// Use daemon startup reconciliation and the immediate observer tick with two
// due minutes. Only the observer advances the scheduler, with accelerated polling.
func TestStandaloneAutomationDaemon(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("AO_SESSION_ID", "must-not-inherit")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	defer st.Close()
	now := time.Now().UTC().Truncate(time.Minute)
	start := now.Add(-2 * time.Minute)
	svc := automation.New(automation.Deps{Store: st, Clock: func() time.Time { return start }, Agents: standaloneSessions(st, root, scheduledDriver{}).manager})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.Equal(t, now.Add(-time.Minute), a.NextRunAt)
	launch := make(chan ports.ChatStartConfig, 4)
	release := make(chan string)
	sessions := standaloneSessions(st, root, scheduledDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, input string) (string, error) {
		launch <- c
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case answer := <-release:
			return answer, nil
		}
	}})
	scheduler, done := startAutomations(ctx, "test", st, sessions.Service, automationobserver.Config{Logger: slog.Default(), Tick: 10 * time.Millisecond, Clock: func() time.Time { return now }}, nil, sessions.manager)
	defer func() { cancel(); <-done }()
	var first ports.ChatStartConfig
	var firstTurn, firstConversation string
	for i := range 2 {
		var c ports.ChatStartConfig
		select {
		case c = <-launch:
		case <-time.After(3 * time.Second):
			t.Fatal("scheduled worker did not start")
		}
		require.False(t, c.Ephemeral || c.DisableTools || c.DisableNetwork || c.ReadOnly)
		require.Equal(t, "model", c.Model)
		require.Equal(t, "low", c.Effort)
		require.NotEmpty(t, c.MCPServers)
		require.Contains(t, c.SystemPrompt, automation.WorkerInstructions)
		entries, err := os.ReadDir(c.WorkspacePath)
		require.NoError(t, err)
		require.Empty(t, entries)
		require.Eventually(t, func() bool {
			rec, found, err := st.GetSession(ctx, c.SessionID)
			return found && err == nil && rec.AutomationLaunchCompleted
		}, time.Second, time.Millisecond)
		rec, found, err := st.GetSession(ctx, c.SessionID)
		require.NoError(t, err)
		require.True(t, found && rec.AutomationInvocation && rec.AutomationLaunchCompleted)
		require.Empty(t, rec.ProjectID)
		require.Empty(t, rec.WorkflowRef)
		require.Empty(t, rec.TaskLifecycle)
		require.NotEmpty(t, rec.Metadata.ProviderConversationID)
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
		require.NotEmpty(t, detail.Turn.TurnID)
		require.Equal(t, detail.Run.ChatTurnID, detail.Turn.TurnID)
		turn, err := st.TurnByID(ctx, detail.Turn.TurnID)
		require.NoError(t, err)
		require.Equal(t, rec.ID, turn.HandledBySessionID)
		require.Equal(t, rec.Metadata.Permissions, detail.Turn.EffectiveApprovalMode)
		require.NotEqual(t, firstTurn, turn.ID)
		require.NotEqual(t, firstConversation, turn.ConversationID)
		firstTurn, firstConversation = turn.ID, turn.ConversationID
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
			driver := scheduledDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, _ string) (string, error) {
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
				driver.startErr = errors.New("missing credential")
			}
			sessions := standaloneSessions(st, root, driver)
			svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Clock: func() time.Time { return now }, Agents: sessions.manager})
			a, err := svc.Create(ctx, standaloneInput())
			require.NoError(t, err)
			now = a.NextRunAt
			err = svc.Tick(ctx, now)
			if scenario == "preflight" {
				require.Error(t, err)
				page, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
				require.NoError(t, err)
				require.Len(t, page.Items, 1)
				require.Equal(t, "provision", page.Items[0].Stage)
				require.Equal(t, domain.AutomationRunFailed, page.Items[0].Status)
				require.NotNil(t, page.Items[0].SessionID)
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
			waitTurn(t, st, c.SessionID)
			if scenario == "crash" || scenario == "dirty" {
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
			restarted := automation.New(automation.Deps{Store: st, Spawner: owner, Clock: func() time.Time { return now }, Agents: sessions.manager})
			err = restarted.Reconcile(ctx)
			detail, readErr := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, readErr)
			require.NotNil(t, detail.Turn)
			if scenario == "unconfirmed" {
				require.Error(t, err)
				require.Equal(t, domain.AutomationRunRunning, detail.Run.Status)
				require.DirExists(t, c.WorkspacePath)
				require.Error(t, restarted.Tick(ctx, now.Add(5*time.Minute)))
				require.Empty(t, launch)
				return
			}
			require.NoError(t, err)
			require.NoDirExists(t, c.WorkspacePath)
			if scenario == "crash" || scenario == "dirty" {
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

type unconfirmedOwner struct{ *scheduledSessions }

func (unconfirmedOwner) Kill(context.Context, domain.SessionID) (bool, error) { return false, nil }

// Manually stop at the boundary between Spawn and MarkRunning. Recovery must
// leave a live launch alone, then adopt its receipt from the same claim.
func TestStandaloneAutomationSlowLeaseAndAdoption(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st := sqlitetest.MustOpen(t)
	release := make(chan struct{})
	started := make(chan struct{})
	sessions := standaloneSessions(st, root, scheduledDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		close(started)
		select {
		case <-release:
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}})
	now := time.Now().UTC().Truncate(time.Minute)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Clock: func() time.Time { return now }, Agents: standaloneSessions(st, root, scheduledDriver{}).manager})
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
	duplicate, _, _, err := sessions.Spawn(ctx, automation.WorkerConfig(v, run))
	require.NoError(t, err)
	require.Equal(t, worker.ID, duplicate.ID)
	now = now.Add(12 * time.Minute)
	require.NoError(t, svc.Tick(ctx, now))
	page, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, page.Items, 4)
	require.Equal(t, domain.AutomationRunRunning, page.Items[3].Status)
	require.True(t, sessions.runtime.HasLiveChatController(worker.ID))
	close(release)
	waitTurn(t, st, worker.ID)
	fresh := automation.New(automation.Deps{Store: st, Spawner: standaloneSessions(st, root, scheduledDriver{}), Clock: func() time.Time { return now }, Agents: sessions.manager})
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
	svc := automation.New(automation.Deps{Store: st, Spawner: standaloneSessions(st, t.TempDir(), scheduledDriver{}), Clock: func() time.Time { return now }, Agents: standaloneSessions(st, t.TempDir(), scheduledDriver{}).manager})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	now = a.NextRunAt
	require.NoError(t, svc.Reconcile(ctx))
	run, ok, err := st.ClaimNextAutomationRun(ctx, now, now.Add(time.Minute))
	require.NoError(t, err)
	require.True(t, ok)
	rec, _, err := st.CreateAutomationSession(ctx, domain.SessionRecord{AutomationInvocation: true, AutomationRunID: &run.ID, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Mode: domain.SessionModeChat, Harness: a.Harness, CreatedAt: now, UpdatedAt: now, Activity: domain.Activity{State: domain.ActivityExited, LastActivityAt: now}, AutomationLaunchCompleted: true, IsTerminated: true, Metadata: domain.SessionMetadata{LatestAssistantUpdate: "unrelated"}})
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
	root := t.TempDir()
	st, err := sqlite.Open(root)
	require.NoError(t, err)
	defer st.Close()
	launched := make(chan ports.ChatStartConfig, 2)
	driver := scheduledDriver{generate: func(ctx context.Context, c ports.ChatStartConfig, input string) (string, error) {
		launched <- c
		<-ctx.Done()
		return "", ctx.Err()
	}}
	sessions := standaloneSessions(st, root, driver)
	now := time.Now().UTC()
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	input := standaloneInput()
	input.Enabled = new(bool)
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	mount := func() chi.Router {
		router := chi.NewRouter()
		router.Route("/api/v1", (&controllers.AutomationsController{Svc: svc}).Register)
		return router
	}
	router := mount()
	path := "automations/" + string(a.ID)
	var result controllers.AutomationControlResponse
	scheduleRequest(t, router, "POST", path+"/run-now", `{"requestId":"manual","expectedRevision":1}`, 200, &result)
	require.NotNil(t, result.Run)
	require.NoError(t, svc.Tick(ctx, now))
	var cfg ports.ChatStartConfig
	select {
	case cfg = <-launched:
	case <-time.After(3 * time.Second):
		t.Fatal("manual run did not start")
	}
	var stop controllers.AutomationControlResponse
	runPath := path + "/runs/" + result.Run.ID
	scheduleRequest(t, router, "POST", runPath+"/stop", `{"requestId":"stop","expectedRevision":1,"expectedAttempt":1}`, 200, &stop)
	require.Equal(t, "cancelled", stop.Run.Status)
	require.NoDirExists(t, cfg.WorkspacePath)
	d, err := svc.Detail(ctx, a.ID, domain.AutomationRunID(result.Run.ID))
	require.NoError(t, err)
	require.NotNil(t, d.Turn)
	require.Equal(t, "cancelled", d.Turn.Outcome)
	require.Equal(t, cfg.SessionID, d.Turn.SessionID)
	require.NoError(t, st.Close())
	st, err = sqlite.Open(root)
	require.NoError(t, err)
	defer st.Close()
	sessions = standaloneSessions(st, root, driver)
	svc = automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager, Clock: func() time.Time { return now }})
	require.NoError(t, svc.Reconcile(ctx))
	router = mount()
	now = now.Add(time.Hour)
	var retry controllers.AutomationControlResponse
	const body = `{"requestId":"retry","expectedRevision":1,"expectedAttempt":1}`
	receipt := scheduleRequest(t, router, "POST", runPath+"/retry", body, 200, &retry)
	require.JSONEq(t, receipt, scheduleRequest(t, router, "POST", runPath+"/retry", body, 200, nil))
	require.Equal(t, string(cfg.SessionID), retry.Run.RetryContext.PriorSessionID)
	require.Equal(t, "cancelled", retry.Run.RetryContext.PriorTurnOutcome)
	d, err = svc.Detail(ctx, a.ID, domain.AutomationRunID(retry.Run.ID))
	require.NoError(t, err)
	require.Contains(t, d.Brief, result.Run.ID)
	require.Contains(t, d.Brief, result.Run.ScheduledFor.Format(time.RFC3339Nano))
	got, err := svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.False(t, got.Enabled)
	require.Equal(t, a.NextRunAt, got.NextRunAt)
	require.Nil(t, got.LastRunAt)
	require.NoError(t, svc.Tick(ctx, now))
	select {
	case next := <-launched:
		require.NotEqual(t, cfg.SessionID, next.SessionID)
		require.NotEqual(t, cfg.WorkspacePath, next.WorkspacePath)
		require.Equal(t, cfg.Permissions, next.Permissions)
	case <-time.After(3 * time.Second):
		t.Fatal("retry did not dispatch")
	}
	scheduleRequest(t, router, "POST", path+"/runs/"+retry.Run.ID+"/stop", `{"requestId":"stop-retry","expectedRevision":1,"expectedAttempt":1}`, 200, &stop)
	require.Equal(t, "cancelled", stop.Run.Status)
}

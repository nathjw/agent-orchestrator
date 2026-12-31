package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	sessionmanager "github.com/aoagents/agent-orchestrator/backend/internal/session_manager"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type workerStore struct {
	*sqlite.Store
	afterInsert func(domain.SessionID)
}

func (s *workerStore) CreateAutomationSession(ctx context.Context, seed domain.SessionRecord) (domain.SessionRecord, bool, error) {
	r, fresh, err := s.Store.CreateAutomationSession(ctx, seed)
	if fresh && s.afterInsert != nil {
		s.afterInsert(r.ID)
	}
	return r, fresh, err
}

type scheduledAgent struct{ ports.Agent }

func (scheduledAgent) GetAgentHooks(context.Context, ports.WorkspaceHookConfig) error { return nil }

func scheduledManager(store sessionmanager.Store, st *sqlite.Store, root string, d scheduledDriver, clock func() time.Time) (*sessionmanager.Manager, *chat.Service) {
	life := lifecycle.New(st, nil)
	runtime := chat.New(chat.Options{Drivers: d, Store: st, NewID: uuid.NewString, Reader: st, Activity: life, Sessions: st, DataDir: root, StopProviderHost: func(context.Context, domain.SessionID) error { return nil }})
	workspace, err := scratch.New(scratch.Options{ManagedRoot: filepath.Join(root, "scratch")})
	if err != nil {
		panic(err)
	}
	mgr := sessionmanager.New(sessionmanager.Deps{Workspace: workspace, DataDir: root, Store: store, Chat: chatLauncher{svc: runtime}, Clock: clock, Lifecycle: life, Agents: cachedBinaryAgents{d.Harness(): scheduledAgent{}}, Defaults: d.defaults})
	return mgr, runtime
}

type scheduledDriver struct {
	harness         domain.AgentHarness
	defaults        sessionmanager.SessionModeDefaults
	startErr        error
	generate        func(context.Context, ports.ChatStartConfig, string) (string, error)
	deny            chan string
	interactiveOnly bool
	unattendedAuto  bool
	onStart         func(context.Context, ports.ChatStartConfig) error
}

func (d scheduledDriver) Harness() domain.AgentHarness {
	if d.harness != "" {
		return d.harness
	}
	return domain.HarnessCodex
}
func (d scheduledDriver) SupportsChat(h domain.AgentHarness) bool { return h == d.Harness() }
func (d scheduledDriver) Driver(h domain.AgentHarness) (ports.ChatDriver, error) {
	if !d.SupportsChat(h) {
		return nil, ports.ErrChatUnsupported
	}
	return d, nil
}
func (d scheduledDriver) SupportsPermissionMode(m ports.PermissionMode) bool {
	return !d.interactiveOnly || m == domain.PermissionModeAuto
}
func (d scheduledDriver) Probe(context.Context) (ports.ChatCapabilities, error) {
	return ports.ChatCapabilities{ports.ChatCapabilityUnattendedAuto: d.unattendedAuto, ports.ChatCapabilityStreaming: true, ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true, ports.ChatCapabilityResume: true}, nil
}
func (d scheduledDriver) Start(ctx context.Context, cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
	if d.onStart != nil {
		if err := d.onStart(ctx, cfg); err != nil {
			return nil, err
		}
	}
	if d.startErr != nil {
		return nil, d.startErr
	}
	life, cancel := context.WithCancel(context.WithoutCancel(ctx))
	return &scheduledConversation{driver: d, cfg: cfg, ctx: life, cancel: cancel, events: make(chan ports.ChatEvent, 8)}, nil
}
func (d scheduledDriver) Resume(context.Context, ports.ChatResumeConfig) (ports.ChatConversation, error) {
	panic("unexpected resume")
}

type scheduledConversation struct {
	driver scheduledDriver
	cfg    ports.ChatStartConfig
	ctx    context.Context
	cancel context.CancelFunc
	events chan ports.ChatEvent
	once   sync.Once
	wg     sync.WaitGroup
}

func (c *scheduledConversation) ProviderConversationID() string {
	return "provider-" + string(c.cfg.SessionID)
}
func (c *scheduledConversation) Capabilities() ports.ChatCapabilities {
	caps, _ := c.driver.Probe(c.ctx)
	return caps
}
func (c *scheduledConversation) Interrupt(context.Context, string) error { c.cancel(); return nil }
func (c *scheduledConversation) ResolveRequest(_ context.Context, _ string, d ports.ChatDecision) error {
	c.driver.deny <- d.ID
	return nil
}
func (c *scheduledConversation) Events() <-chan ports.ChatEvent { return c.events }
func (c *scheduledConversation) Close() error {
	c.once.Do(func() { c.cancel(); c.wg.Wait(); close(c.events) })
	return nil
}
func (c *scheduledConversation) SendTurn(_ context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		c.events <- ports.ChatEvent{Kind: ports.ChatEventTurnStarted, ProviderTurnID: "opening"}
		if c.driver.deny != nil {
			c.events <- ports.ChatEvent{Kind: ports.ChatEventApprovalRequested, ProviderTurnID: "opening", RequestID: "approve", Decisions: []ports.ChatDecisionOption{{ID: "yes", Kind: ports.ChatDecisionAllowOnce}, {ID: "no", Kind: ports.ChatDecisionRejectOnce}}}
			<-c.ctx.Done()
			return
		}
		text, err := c.driver.generate(c.ctx, c.cfg, msg.Text)
		if c.ctx.Err() != nil {
			return
		}
		c.events <- ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: "opening", ProviderItemID: "response", Text: text}
		c.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "opening", TurnState: domain.TurnStateCompleted, Err: err}
	}()
	return ports.ChatTurnRef{ProviderTurnID: "opening"}, nil
}

func TestAutomationUnexpectedApproval(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	denied := make(chan string, 1)
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{deny: denied})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	select {
	case decision := <-denied:
		require.Equal(t, "no", decision)
	case <-time.After(2 * time.Second):
		t.Fatal("approval remained unresolved")
	}
	rows, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	rec := rows[0]
	c, err := sessions.runtime.Controller(rec.ID)
	require.NoError(t, err)
	require.ErrorIs(t, c.SetSettings(ctx, domain.ConversationSettings{ApprovalMode: domain.PermissionModeAuto}), chat.ErrApprovalChanged)
	conv, err := st.ConversationForSession(ctx, rec.ID)
	require.NoError(t, err)
	pending, err := st.HasPendingConversationInteractions(ctx, conv.ID)
	require.NoError(t, err)
	require.False(t, pending)
	require.NoError(t, svc.Reconcile(ctx))
	detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunFailed, detail.Run.Status)
	require.NotNil(t, detail.Turn)
	require.Contains(t, detail.Turn.Error, "human approval")
	require.NotEmpty(t, detail.Turn.TurnID)
	require.Equal(t, domain.PermissionModeDefault, detail.Turn.EffectiveApprovalMode)
	stopped, _, err := st.GetSession(ctx, rec.ID)
	require.NoError(t, err)
	require.True(t, stopped.IsTerminated)
	require.NoDirExists(t, rec.Metadata.WorkspacePath)
	require.NoError(t, svc.Reconcile(ctx))
}

type scheduledDefaults struct{ dir string }

func (d scheduledDefaults) DefaultSessionMode(context.Context) domain.SessionMode {
	return domain.SessionModeTUI
}
func (d scheduledDefaults) MemoryDirectory(context.Context) (string, error) { return d.dir, nil }

func TestAutomationMemoryReview(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	root, dir := t.TempDir(), t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("- A private index entry\n"), 0600))
	launched := make(chan ports.ChatStartConfig, 2)
	driver := scheduledDriver{unattendedAuto: true, defaults: scheduledDefaults{dir}, harness: domain.HarnessDeepSeek, generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		launched <- c
		return "done", nil
	}}
	hybrid := driver
	hybrid.unattendedAuto = false
	modes := standaloneSessions(st, root, hybrid).manager.AutomationAgent(ctx, "", driver.harness)
	require.NotContains(t, modes.ApprovalModes, domain.PermissionModeAuto)
	first := standaloneSessions(st, root, driver)
	svc := automation.New(automation.Deps{Store: st, Spawner: first, Agents: first.manager})
	input := standaloneInput()
	input.Harness = driver.harness
	input.ApprovalMode = domain.PermissionModeAuto
	input.UseMemories = true
	input.MemoryScope = "host"
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	sessions := standaloneSessions(st, root, driver)
	svc = automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	require.NotEqual(t, first.manager.LaunchMemories(ctx, domain.ProjectRecord{}, driver.harness).Key, sessions.manager.LaunchMemories(ctx, domain.ProjectRecord{}, driver.harness).Key)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	cfg := <-launched
	require.Contains(t, cfg.SystemPrompt, "private index entry")
	waitTurn(t, st, cfg.SessionID)
	require.NoError(t, svc.Reconcile(ctx))
	rec, _, err := st.GetSession(ctx, cfg.SessionID)
	require.NoError(t, err)
	require.True(t, rec.UseMemories)
	project := domain.ProjectRecord{ID: "p", Path: t.TempDir(), RegisteredAt: time.Now(), Config: domain.ProjectConfig{MemoryDirectory: dir}}
	require.NoError(t, st.UpsertProject(ctx, project))
	changed := a
	changed.ProjectID, changed.Target = domain.ProjectID(project.ID), domain.AutomationWorktree
	require.ErrorContains(t, sessions.manager.ValidateAutomationAgent(ctx, changed), "memory source")
	changed.MemoryScope = "project"
	require.NoError(t, sessions.manager.ValidateAutomationAgent(ctx, changed))
	require.NoError(t, os.Rename(dir, filepath.Join(root, "unavailable")))
	_, err = svc.Control(ctx, "manual", domain.AutomationControl{AutomationID: a.ID, ExpectedRevision: a.Revision, Action: domain.AutomationRunNow})
	require.Error(t, err)
	off, empty := false, ""
	updated, err := svc.Update(ctx, a.ID, automation.UpdateInput{ExpectedRevision: &a.Revision, RequestID: "off", UseMemories: &off, MemoryScope: &empty})
	require.NoError(t, err)
	require.False(t, updated.UseMemories)
	detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, "host", detail.Version.MemoryScope)
	require.True(t, detail.Version.UseMemories)
	require.Equal(t, domain.PermissionModeAuto, detail.Turn.EffectiveApprovalMode)
	require.NotContains(t, detail.Brief, dir)
	require.NotContains(t, detail.Brief, "private index entry")
	require.NoError(t, os.Rename(filepath.Join(root, "unavailable"), dir))
	require.NoError(t, svc.Tick(ctx, updated.NextRunAt))
	cfg = <-launched
	require.NotContains(t, cfg.SystemPrompt, "private index entry")
	waitTurn(t, st, cfg.SessionID)
	require.NoError(t, svc.Reconcile(ctx))
}

type scheduledAccounts struct {
	ports.AgentAccountLaunchEnv
	deleted bool
	bound   string
}

func (a *scheduledAccounts) ValidateAccount(_ context.Context, _ domain.AgentHarness, id string) error {
	if a.deleted || id != "chosen" {
		return errors.New("login unavailable")
	}
	return nil
}
func (a *scheduledAccounts) BindSession(ctx context.Context, _ domain.SessionID, h domain.AgentHarness, id string) error {
	a.bound = id
	return a.ValidateAccount(ctx, h, id)
}
func (*scheduledAccounts) SessionLaunchEnv(context.Context, domain.SessionID) (map[string]string, error) {
	return map[string]string{"LOGIN": "chosen"}, nil
}
func (*scheduledAccounts) SessionLaunchEnvWith(context.Context, domain.SessionID, string) (map[string]string, error) {
	return map[string]string{"LOGIN": "chosen"}, nil
}

func TestAutomationLoginAndPolicy(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	root := t.TempDir()
	unavailable := standaloneSessions(st, root, scheduledDriver{interactiveOnly: true}).manager.AutomationAgent(ctx, "", domain.HarnessCodex)
	require.Empty(t, unavailable.ApprovalModes)
	require.NotEmpty(t, unavailable.Unavailable)
	launched := make(chan ports.ChatStartConfig, 2)
	sessions := standaloneSessions(st, root, scheduledDriver{generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		launched <- c
		return "done", nil
	}})
	accounts := &scheduledAccounts{}
	sessions.manager.SetAgentAccounts(accounts)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	input := standaloneInput()
	input.AccountID = "chosen"
	input.ApprovalMode = ""
	_, err := svc.Create(ctx, input)
	require.Error(t, err)
	input.ApprovalMode = domain.PermissionModeDefault
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	cfg := <-launched
	require.Equal(t, "chosen", accounts.bound)
	require.Equal(t, "chosen", cfg.Env["LOGIN"])
	waitTurn(t, st, cfg.SessionID)
	require.NoError(t, svc.Reconcile(ctx))
	ordinary, _, _, err := sessions.Spawn(ctx, ports.SpawnConfig{
		Harness: input.Harness, Kind: domain.KindWorker, TaskType: domain.TaskPlanning,
		RequestedMode: domain.SessionModeChat, Prompt: "ordinary", AgentAccountID: input.AccountID,
		EffortOverride: true, ExpectedApprovalMode: input.ApprovalMode,
		AgentConfig: ports.AgentConfig{Permissions: input.ApprovalMode, Model: input.Model, Effort: input.Effort},
	})
	require.NoError(t, err)
	regular := <-launched
	require.Equal(t, ordinary.ID, regular.SessionID)
	require.Equal(t, cfg.Env["LOGIN"], regular.Env["LOGIN"])
	require.Equal(t, cfg.Model, regular.Model)
	require.Equal(t, cfg.Effort, regular.Effort)
	require.Equal(t, cfg.Permissions, regular.Permissions)
	require.Equal(t, len(cfg.MCPServers), len(regular.MCPServers))
	require.False(t, ordinary.AutomationInvocation)
	require.NotContains(t, regular.SystemPrompt, automation.WorkerInstructions)
	err = sessions.runtime.StopTaskChat(ctx, ordinary.ID)
	require.NoError(t, err)
	accounts.deleted = true
	_, err = svc.Control(ctx, "manual", domain.AutomationControl{AutomationID: a.ID, ExpectedRevision: a.Revision, Action: domain.AutomationRunNow})
	require.Error(t, err)
	require.Error(t, svc.Tick(ctx, a.NextRunAt.Add(time.Minute)))
	require.Empty(t, launched)
}

func TestAutomationStopDuringProviderStartup(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	st := sqlitetest.MustOpen(t)
	started := make(chan ports.ChatStartConfig, 1)
	driver := scheduledDriver{onStart: func(ctx context.Context, c ports.ChatStartConfig) error {
		started <- c
		<-ctx.Done()
		return ctx.Err()
	}}
	sessions := standaloneSessions(st, t.TempDir(), driver)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	finished := make(chan error, 1)
	go func() { finished <- svc.Tick(ctx, a.NextRunAt) }()
	var cfg ports.ChatStartConfig
	select {
	case cfg = <-started:
	case err := <-finished:
		t.Fatalf("launch ended early: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	rec, _, err := st.GetSession(ctx, cfg.SessionID)
	require.NoError(t, err)
	cmd := domain.AutomationControl{Action: domain.AutomationStop, AutomationID: a.ID, ExpectedRevision: a.Revision, RunID: *rec.AutomationRunID, ExpectedAttempt: new(int64(1))}
	_, err = svc.Control(ctx, "cancel", cmd)
	require.NoError(t, err)
	select {
	case <-finished:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, svc.Reconcile(ctx))
	detail, err := svc.Detail(ctx, a.ID, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunCancelled, detail.Run.Status)
	require.NoDirExists(t, cfg.WorkspacePath)
}

func TestAutomationProviderFallback(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{harness: domain.HarnessClaudeCode})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	input := standaloneInput()
	input.Harness = domain.HarnessClaudeCode
	input.Model, input.Effort = "", ""
	input.ApprovalMode = domain.PermissionModeBypassPermissions
	input.UseMemories, input.MemoryScope = true, "host"
	_, err := svc.Create(ctx, input)
	require.Error(t, err)
	input.UseMemories, input.MemoryScope = false, ""
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	// The provider opens without the negotiated permission selector.
	require.Error(t, svc.Tick(ctx, a.NextRunAt))
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.Equal(t, domain.AutomationRunFailed, runs.Items[0].Status)
	require.Empty(t, runs.Items[0].ChatTurnID)
}

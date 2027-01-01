package daemon

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agentaccount"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/gitworktree"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/workspace/scratch"
	"github.com/aoagents/agent-orchestrator/backend/internal/agentcli"
	"github.com/aoagents/agent-orchestrator/backend/internal/artifactversions"
	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentaccounts"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/automation"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/session"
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
	chatStore := chat.Store(st)
	if d.chatStore != nil {
		chatStore = d.chatStore
	}
	runtime := chat.New(chat.Options{Drivers: d, Store: chatStore, Renders: attachmentstore.New(root), NewID: uuid.NewString, Reader: st, Activity: life, Sessions: st, DataDir: root, StopProviderHost: func(context.Context, domain.SessionID) error { return nil }})
	workspace, err := scratch.New(scratch.Options{ManagedRoot: filepath.Join(root, "scratch")})
	if err != nil {
		panic(err)
	}
	if d.workspace == nil {
		d.workspace = workspace
	}
	mgr := sessionmanager.New(sessionmanager.Deps{Workspace: d.workspace, AgentCLI: d.broker, DataDir: root, Store: store, Chat: chatLauncher{svc: runtime}, Clock: clock, Lifecycle: life, Agents: cachedBinaryAgents{d.Harness(): scheduledAgent{}}, Defaults: d.defaults})
	return mgr, runtime
}

type scheduledDriver struct {
	compact         func(*scheduledConversation) error
	recovery        func(domain.SessionID, domain.ConversationSource) (string, error)
	checkpoint      bool
	broker          *agentcli.Broker
	workspace       ports.Workspace
	chatStore       chat.Store
	prepare         bool
	ackAfterDenial  func(string)
	messages        []ports.ChatEvent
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
	return ports.ChatCapabilities{ports.ChatCapabilityCompaction: d.compact != nil, ports.ChatCapabilityConversationCheckpoint: d.checkpoint, ports.ChatCapabilityFork: d.checkpoint, ports.ChatCapabilityUnattendedAuto: d.unattendedAuto, ports.ChatCapabilityStreaming: true, ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true, ports.ChatCapabilityResume: true}, nil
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
	c := &scheduledConversation{driver: d, cfg: cfg, ctx: life, cancel: cancel, events: make(chan ports.ChatEvent, 8)}
	if d.ackAfterDenial != nil {
		return &acknowledgingConversation{c}, nil
	}
	if d.harness == domain.HarnessOpenCodeV2 {
		return &buildPlanConversation{c}, nil
	}
	if d.prepare {
		return &preparingConversation{c}, nil
	}
	return c, nil
}
func (d scheduledDriver) Resume(context.Context, ports.ChatResumeConfig) (ports.ChatConversation, error) {
	panic("unexpected resume")
}

type acknowledgingConversation struct{ *scheduledConversation }

func (c *acknowledgingConversation) AcknowledgeProviderEvent(_ context.Context, id string) error {
	c.driver.ackAfterDenial(id)
	return nil
}

type buildPlanConversation struct{ *scheduledConversation }

func (c *buildPlanConversation) Capabilities() ports.ChatCapabilities {
	caps := c.scheduledConversation.Capabilities()
	caps[ports.ChatCapabilityConfigOptions] = true
	return caps
}
func (c *buildPlanConversation) ListConfigOptions(context.Context) ([]ports.ChatConfigOption, error) {
	return []ports.ChatConfigOption{{
		ID: "mode", Category: "mode", Type: ports.ChatConfigOptionSelect,
		Current: ports.ChatConfigOptionValue{Select: "build"},
		Choices: []ports.ChatConfigOptionChoice{{Value: "build"}, {Value: "plan"}},
	}}, nil
}
func (c *buildPlanConversation) SetConfigOption(context.Context, string, ports.ChatConfigOptionValue) ([]ports.ChatConfigOption, error) {
	return nil, ports.ErrChatConfigOptionInvalid
}

type preparingConversation struct{ *scheduledConversation }

func (c *preparingConversation) PrepareStartupIntegration(ctx context.Context, settings ports.ChatTurnSettings, guard func(context.Context, []ports.ChatEvent) error) error {
	return guard(ctx, nil)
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
			c.events <- ports.ChatEvent{Kind: ports.ChatEventApprovalRequested, ProviderEventID: "request", ProviderTurnID: "opening", RequestID: "approve", Decisions: []ports.ChatDecisionOption{{ID: "yes", Kind: ports.ChatDecisionAllowOnce}, {ID: "no", Kind: ports.ChatDecisionRejectOnce}}}
			<-c.ctx.Done()
			if c.driver.ackAfterDenial == nil {
				return
			}
			c.events <- ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: "opening", ProviderItemID: "late", Text: "late success"}
			c.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderEventID: "completion", ProviderTurnID: "opening", TurnState: domain.TurnStateCompleted}
			return
		}
		if c.driver.messages != nil {
			for _, e := range c.driver.messages {
				c.events <- e
			}
			c.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "opening", TurnState: domain.TurnStateCompleted}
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

func scheduledTestInput(t *testing.T, st *sqlite.Store, project bool) automation.CreateInput {
	t.Helper()
	input := standaloneInput()
	if project {
		human := filepath.Join(t.TempDir(), "human")
		worktreeRemote(t, human)
		require.NoError(t, st.UpsertProject(t.Context(), domain.ProjectRecord{ID: "p", Path: human, RegisteredAt: time.Now()}))
		input.ProjectID, input.Target = "p", domain.AutomationWorktree
	}
	return input
}

func TestAutomationUnexpectedApproval(t *testing.T) {
	t.Run("standalone", func(t *testing.T) { testAutomationUnexpectedApproval(t, false, false) })
	t.Run("event", func(t *testing.T) { testAutomationUnexpectedApproval(t, true, true) })
	t.Run("project", func(t *testing.T) { testAutomationUnexpectedApproval(t, true, false) })
}

func testAutomationUnexpectedApproval(t *testing.T, project, event bool) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	denied := make(chan string, 1)
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{deny: denied})
	svc := automation.New(automation.Deps{Readers: []automation.EventReader{fixtureEventReader{"fixture-reader-secret"}}, Store: st, Spawner: sessions, Agents: sessions.manager})
	input := scheduledTestInput(t, st, project)
	if event {
		input = fixtureSubscription(input)
	}
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	at := a.NextRunAt
	if event {
		at = time.Now().UTC()
		require.NoError(t, svc.Tick(ctx, at))
	}
	require.NoError(t, svc.Tick(ctx, at))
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
	require.False(t, sessions.runtime.HasLiveChatController(rec.ID))
	require.False(t, sessions.manager.LaunchInFlight(rec.ID))
	require.Error(t, sessions.runtime.Resolve(ctx, rec.ID, "approve", ports.ChatDecision{ID: "yes"}))
	require.Empty(t, denied)
	require.NoError(t, svc.Reconcile(ctx))
	require.NoError(t, svc.Tick(ctx, at))
	runs, err := svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Len(t, runs.Items, 1)
	require.EqualValues(t, 1, runs.Items[0].AttemptCount)
	require.Equal(t, domain.AutomationRunFailed, runs.Items[0].Status)
}

func TestOrdinaryChatAndTaskCanApprove(t *testing.T) {
	for _, project := range []domain.ProjectID{"", "p"} {
		t.Run(map[bool]string{true: "Task", false: "Chat"}[project != ""], func(t *testing.T) {
			ctx := t.Context()
			st := sqlitetest.MustOpen(t)
			root := t.TempDir()
			decisions := make(chan string, 1)
			d := scheduledDriver{deny: decisions}
			if project != "" {
				human := filepath.Join(t.TempDir(), "human")
				worktreeRemote(t, human)
				require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: string(project), Path: human, RegisteredAt: time.Now()}))
				ws, err := gitworktree.New(gitworktree.Options{ManagedRoot: filepath.Join(root, "tasks"), RepoResolver: gitworktree.StaticRepoResolver{"p": human}})
				require.NoError(t, err)
				d.workspace = ws
			}
			sessions := standaloneSessions(st, root, d)
			cfg := ports.SpawnConfig{ProjectID: project, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, Harness: domain.HarnessCodex,
				RequestedMode: domain.SessionModeChat, Prompt: "manual", AgentConfig: ports.AgentConfig{Permissions: domain.PermissionModeAcceptEdits}}
			if project != "" {
				cfg.Branch = "manual"
			}
			ordinary, _, _, err := sessions.Spawn(ctx, cfg)
			require.NoError(t, err)
			defer sessions.runtime.StopTaskChat(ctx, ordinary.ID)
			require.False(t, ordinary.AutomationInvocation)
			conv, err := st.ConversationForSession(ctx, ordinary.ID)
			require.NoError(t, err)
			require.Eventually(t, func() bool {
				pending, err := st.HasPendingConversationInteractions(ctx, conv.ID)
				return err == nil && pending
			}, 3*time.Second, time.Millisecond)
			require.Empty(t, decisions)
			require.NoError(t, sessions.runtime.Resolve(ctx, ordinary.ID, "approve", ports.ChatDecision{ID: "yes"}))
			select {
			case decision := <-decisions:
				require.Equal(t, "yes", decision)
			case <-time.After(3 * time.Second):
				t.Fatal("manual approval was not forwarded")
			}
		})
	}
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

// Substitute only the signed-in provider response. Account selection,
// session bindings and credential environment use the normal Codex adapter.
type fixtureCodex struct{ agentaccount.Codex }

func (*fixtureCodex) Identity(context.Context, string) (domain.AgentAccountIdentityCheck, error) {
	return domain.AgentAccountIdentityCheck{Email: "work@example.test", SignedIn: true, LoggedIn: true}, nil
}
func (*fixtureCodex) Limits(context.Context, string) (domain.AgentAccountLimits, error) {
	return domain.AgentAccountLimits{}, nil
}

func TestAutomationLoginAndPolicy(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("OPENAI_API_KEY", "must-not-override-login")
	t.Run("memories off", func(t *testing.T) { compareCodexLaunch(t, false) })
	t.Run("host memories", func(t *testing.T) { compareCodexLaunch(t, true) })
}

func compareCodexLaunch(t *testing.T, useMemories bool) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	root, dir := t.TempDir(), t.TempDir()
	const marker = "fixture memory index"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte(marker), 0600))
	unavailable := standaloneSessions(st, root, scheduledDriver{interactiveOnly: true}).manager.AutomationAgent(ctx, "", domain.HarnessCodex)
	require.Empty(t, unavailable.ApprovalModes)
	require.NotEmpty(t, unavailable.Unavailable)
	launched := make(chan ports.ChatStartConfig, 2)
	sessions := standaloneSessions(st, root, scheduledDriver{defaults: scheduledDefaults{dir}, generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		launched <- c
		return "done", nil
	}})
	home := t.TempDir()
	require.NoError(t, st.CreateAgentAccount(ctx, domain.AgentAccount{ID: "chosen", Provider: domain.AgentAccountProviderCodex, Home: home, Email: "work@example.test", CreatedAt: time.Now()}))
	provider := &fixtureCodex{agentaccount.Codex{DeviceHome: t.TempDir()}}
	accounts := agentaccounts.New(st, []ports.AgentAccountProviderCLI{provider}, t.TempDir(), nil, slog.Default())
	sessions.manager.SetAgentAccounts(accounts)
	svc := automation.New(automation.Deps{Readers: []automation.EventReader{fixtureEventReader{"fixture-reader-secret"}}, Store: st, Spawner: sessions, Agents: sessions.manager})
	input := standaloneInput()
	input.AccountID = "chosen"
	input.UseMemories = useMemories
	if useMemories {
		input.MemoryScope = "host"
	}
	input.ApprovalMode = ""
	_, err := svc.Create(ctx, input)
	require.Error(t, err)
	input.ApprovalMode = domain.PermissionModeDefault
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	cfg := <-launched
	require.Equal(t, home, cfg.Env["CODEX_HOME"])
	require.Empty(t, cfg.Env["ANTHROPIC_API_KEY"])
	waitTurn(t, st, cfg.SessionID)
	require.NoError(t, svc.Reconcile(ctx))
	compareAutomationRuns(t, st, svc, a, input, cfg, launched)
	ordinary, _, _, err := sessions.Spawn(ctx, ports.SpawnConfig{
		Harness: input.Harness, Kind: domain.KindWorker, TaskType: domain.TaskPlanning,
		RequestedMode: domain.SessionModeChat, Prompt: "ordinary", AgentAccountID: input.AccountID,
		EffortOverride: true, ExpectedApprovalMode: input.ApprovalMode, UseMemories: useMemories,
		AgentConfig: ports.AgentConfig{Permissions: input.ApprovalMode, Model: input.Model, Effort: input.Effort},
	})
	require.NoError(t, err)
	regular := <-launched
	require.Equal(t, ordinary.ID, regular.SessionID)
	require.Equal(t, cfg.Env["CODEX_HOME"], regular.Env["CODEX_HOME"])
	// A missing overlay entry would inherit the daemon's API key.
	for _, launch := range []ports.ChatStartConfig{cfg, regular} {
		id := launch.SessionID
		key, present := launch.Env["OPENAI_API_KEY"]
		require.True(t, present, "missing API key override for session %s", id)
		require.True(t, key == "", "expected an empty API key override for session %s", id)
		binding, found, err := st.GetSessionAgentAccount(ctx, id, domain.AgentAccountProviderCodex)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, input.AccountID, binding)
		rec, found, err := st.GetSession(ctx, id)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, input.ApprovalMode, rec.Metadata.Permissions)
		require.Equal(t, useMemories, rec.UseMemories)
	}
	require.Equal(t, useMemories, strings.Contains(cfg.SystemPrompt, marker))
	require.Equal(t, useMemories, strings.Contains(regular.SystemPrompt, marker))
	require.Equal(t, cfg.Model, regular.Model)
	require.Equal(t, cfg.Effort, regular.Effort)
	require.Equal(t, cfg.Permissions, regular.Permissions)
	require.NotEmpty(t, cfg.MCPServers)
	require.Len(t, regular.MCPServers, len(cfg.MCPServers))
	for i, server := range cfg.MCPServers {
		require.Equal(t, server.Name, regular.MCPServers[i].Name)
		require.Equal(t, server.Type, regular.MCPServers[i].Type)
	}
	require.Equal(t, cfg.DisableNetwork, regular.DisableNetwork)
	require.Equal(t, cfg.DisableTools, regular.DisableTools)
	require.Equal(t, cfg.ReadOnly, regular.ReadOnly)
	require.False(t, ordinary.AutomationInvocation)
	require.NotContains(t, regular.SystemPrompt, automation.WorkerInstructions)
	err = sessions.runtime.StopTaskChat(ctx, ordinary.ID)
	require.NoError(t, err)
	require.NoError(t, st.DeleteAgentAccount(ctx, input.AccountID))
	_, err = svc.Control(ctx, "manual", domain.AutomationControl{AutomationID: a.ID, ExpectedRevision: a.Revision, Action: domain.AutomationRunNow})
	require.Error(t, err)
	require.Error(t, svc.Tick(ctx, a.NextRunAt.Add(time.Minute)))
	require.Empty(t, launched)
}

func TestAutomationStopDuringProviderStartup(t *testing.T) {
	t.Run("standalone", func(t *testing.T) { testAutomationStopDuringProviderStartup(t, false) })
	t.Run("project", func(t *testing.T) { testAutomationStopDuringProviderStartup(t, true) })
}

func testAutomationStopDuringProviderStartup(t *testing.T, project bool) {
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
	a, err := svc.Create(ctx, scheduledTestInput(t, st, project))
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

func TestAutomationStartupPreparation(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	sent := make(chan ports.ChatStartConfig, 1)
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{harness: domain.HarnessDeepSeek, prepare: true, generate: func(_ context.Context, c ports.ChatStartConfig, _ string) (string, error) {
		sent <- c
		return "prepared", nil
	}})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	input := standaloneInput()
	input.Harness, input.ApprovalMode = domain.HarnessDeepSeek, domain.PermissionModeBypassPermissions
	a, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	select {
	case launch := <-sent:
		require.Equal(t, input.ApprovalMode, launch.Permissions)
		waitTurn(t, st, launch.SessionID)
		_, err = sessions.runtime.Send(ctx, launch.SessionID, ports.ChatUserMessage{Text: "another prompt"})
		require.ErrorIs(t, err, domain.ErrTaskAgentReadOnly)
	case <-time.After(3 * time.Second):
		t.Fatal("SendTurn was not reached")
	}
	require.NoError(t, svc.Reconcile(ctx))
}

func TestAutomationInteractionCaptureRetry(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	denied := make(chan string, 1)
	faults := &invocationFaults{Store: st}
	var captured domain.AutomationRunID
	faults.capture = func(_ context.Context, turn domain.AutomationTurn) error {
		captured = turn.ID
		if faults.calls.Add(1) == 1 {
			return errors.New("transient capture failure")
		}
		return nil
	}
	acks := make(chan string, 2)
	ack := func(eventID string) {
		run, found, err := st.GetAutomationRun(ctx, captured)
		if err != nil || !found || !strings.Contains(run.TurnResult, domain.AutomationInteractionFailure) {
			eventID = "premature " + eventID
		}
		acks <- eventID
	}
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{deny: denied, ackAfterDenial: ack, chatStore: faults})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	select {
	case decision := <-denied:
		require.Equal(t, "no", decision)
	case <-time.After(3 * time.Second):
		t.Fatal("approval not denied")
	}
	for _, want := range []string{"request", "completion"} {
		select {
		case got := <-acks:
			require.Equal(t, want, got)
		case <-time.After(3 * time.Second):
			t.Fatalf("missing acknowledgement for %s", want)
		}
	}
	rows, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	waitTurn(t, st, rows[0].ID)
	require.NoError(t, svc.Reconcile(ctx))
	detail, err := svc.Detail(ctx, a.ID, *rows[0].AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunFailed, detail.Run.Status)
	require.Equal(t, domain.AutomationInteractionFailure, detail.Turn.Error)
	require.Empty(t, detail.Turn.Answer)
	require.NotEmpty(t, rows[0].Metadata.Prompt)
	require.Equal(t, rows[0].Metadata.Prompt, detail.Turn.Brief)
	require.EqualValues(t, 2, faults.calls.Load())
}

func TestAutomationScratchRemovalReceipt(t *testing.T) {
	ctx := t.Context()
	st := &invocationFaults{Store: sqlitetest.MustOpen(t), failRelease: true}
	svc, mgr := st.worker(t.TempDir(), time.Now)
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	rows, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	rec := rows[0]
	waitTurn(t, st.Store, rec.ID)
	require.ErrorContains(t, svc.Reconcile(ctx), "cleanup facts unavailable")
	require.NoDirExists(t, rec.Metadata.WorkspacePath)
	run, _, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Equal(t, domain.AutomationRunRunning, run.Status)
	st.failRelease = false
	require.NoError(t, svc.Reconcile(ctx))
	facts, ok, err := st.GetSessionCleanupFacts(ctx, rec.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, domain.DispositionRemoved, facts.WorkspaceDisposition)
	require.Equal(t, rec.CleanupGeneration, facts.SessionGeneration)
	require.NoError(t, mgr.DeleteSession(ctx, rec.ID, false))
	_, found, err := st.GetSession(ctx, rec.ID)
	require.NoError(t, err)
	require.False(t, found)
}

func TestAutomationSignedRender(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	root := t.TempDir()
	st := sqlitetest.MustOpen(t)
	release := make(chan struct{})
	sessions := standaloneSessions(st, root, scheduledDriver{generate: func(ctx context.Context, _ ports.ChatStartConfig, _ string) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "done", nil
		}
	}})
	sess := session.NewWithDeps(session.Deps{Manager: sessions.manager, Store: st, DataDir: root, ArtifactTracker: artifactversions.New(st, root, slog.Default())})
	sessions.runtime.SetArtifactRegistrar(sess.RegisterRetainedArtifact)
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	a, err := svc.Create(ctx, standaloneInput())
	require.NoError(t, err)
	require.NoError(t, svc.Tick(ctx, a.NextRunAt))
	rows, err := st.ListAllSessions(ctx)
	require.NoError(t, err)
	rec := rows[0]
	defer sessions.runtime.StopTaskChat(ctx, rec.ID)
	run, _, err := st.GetAutomationRun(ctx, *rec.AutomationRunID)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		turn, e := st.TurnByID(ctx, run.ChatTurnID)
		return e == nil && turn.State == domain.TurnStateRunning && turn.ProviderTurnID != ""
	}, time.Second, time.Millisecond)
	_, err = sessions.runtime.PublishRender(ctx, rec.ID, chat.RenderInput{Title: "unsigned", HTML: "<p>test</p>"})
	require.ErrorIs(t, err, domain.ErrTaskAgentReadOnly)
	b, err := agentcli.New(root, st)
	require.NoError(t, err)
	brokerCtx, stopBroker := context.WithCancel(ctx)
	router := chi.NewRouter()
	router.Route("/api/v1", (&controllers.ConversationsController{Svc: sessions.runtime}).Register)
	done := make(chan struct{})
	go func() { defer close(done); _ = b.Serve(brokerCtx, router) }()
	defer func() { stopBroker(); <-done }()
	env, err := b.Env(ctx, agentcli.Principal{SessionID: string(rec.ID)})
	require.NoError(t, err)
	tr, ok, err := agentcli.Client(func(k string) string { return env[k] })
	require.NoError(t, err)
	require.True(t, ok)
	req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1/api/v1/sessions/"+string(rec.ID)+"/renders", strings.NewReader(`{"title":"Report","html":"<p>result</p>","artifact":true}`))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	resp, err := tr.RoundTrip(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, 201, resp.StatusCode, string(data))
	require.Contains(t, string(data), `"registered":true`)
	close(release)
	waitTurn(t, st, rec.ID)
	late, err := http.NewRequestWithContext(ctx, "POST", req.URL.String(), strings.NewReader(`{"title":"Late","html":"<p>after turn</p>","artifact":true}`))
	require.NoError(t, err)
	late.Header.Set("Content-Type", "application/json")
	rejected, err := tr.RoundTrip(late)
	require.NoError(t, err)
	rejected.Body.Close()
	require.Equal(t, http.StatusConflict, rejected.StatusCode)
	require.NoError(t, svc.Reconcile(ctx))
	detail, err := svc.Detail(ctx, a.ID, run.ID)
	require.NoError(t, err)
	require.Len(t, detail.Turn.Artifacts, 1)
	require.FileExists(t, filepath.Join(rec.Metadata.ArtifactDir, detail.Turn.Artifacts[0].Path))
}

func TestAutomationAnswerPhase(t *testing.T) {
	for _, tc := range []struct {
		name   string
		final  bool
		answer string
	}{
		{"commentary only", false, ""}, {"empty final", true, ""}, {"final answer", true, "finished"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			st := sqlitetest.MustOpen(t)
			events := []ports.ChatEvent{
				{Kind: ports.ChatEventMessageDelta, ProviderTurnID: "opening", ProviderItemID: "progress", Delta: "Checking"},
				{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: "opening", ProviderItemID: "progress", Text: "Checking the files", AssistantPhase: "commentary"},
			}
			if tc.final {
				events = append(events, ports.ChatEvent{Kind: ports.ChatEventMessageCompleted, ProviderTurnID: "opening", ProviderItemID: "final", Text: tc.answer, AssistantPhase: "final_answer"})
			}
			sessions := standaloneSessions(st, root, scheduledDriver{messages: events})
			svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
			a, err := svc.Create(ctx, standaloneInput())
			require.NoError(t, err)
			require.NoError(t, svc.Tick(ctx, a.NextRunAt))
			rows, err := st.ListAllSessions(ctx)
			require.NoError(t, err)
			rec := rows[0]
			waitTurn(t, st, rec.ID)
			require.NoError(t, sessions.runtime.StopTaskChat(ctx, rec.ID))
			fresh := standaloneSessions(st, root, scheduledDriver{})
			restarted := automation.New(automation.Deps{Store: st, Spawner: fresh, Agents: fresh.manager})
			require.NoError(t, restarted.Reconcile(ctx))
			detail, err := restarted.Detail(ctx, a.ID, *rec.AutomationRunID)
			require.NoError(t, err)
			require.Equal(t, tc.answer, detail.Turn.Answer)
			if tc.answer == "" {
				require.Equal(t, domain.AutomationRunFailed, detail.Run.Status)
				require.Contains(t, detail.Turn.Error, "no final answer")
			} else {
				require.Equal(t, domain.AutomationRunCompleted, detail.Run.Status)
			}
		})
	}
}

func TestAutomationOpenCodeBuildPlan(t *testing.T) {
	ctx := t.Context()
	st := sqlitetest.MustOpen(t)
	const h = domain.HarnessOpenCodeV2
	var started atomic.Bool
	sent := make(chan struct{}, 1)
	sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{
		harness: h,
		onStart: func(context.Context, ports.ChatStartConfig) error { started.Store(true); return nil },
		generate: func(context.Context, ports.ChatStartConfig, string) (string, error) {
			sent <- struct{}{}
			return "done", nil
		},
	})
	svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
	input := standaloneInput()
	input.Harness, input.ApprovalMode = h, domain.PermissionModeBypassPermissions
	t.Run("authoring", func(t *testing.T) {
		agent := sessions.manager.AutomationAgent(ctx, "", h)
		require.Empty(t, agent.ApprovalModes)
		require.NotEmpty(t, agent.Unavailable)
		_, err := svc.Create(ctx, input)
		require.Error(t, err)
	})
	t.Run("saved revision", func(t *testing.T) {
		now := time.Now().UTC()
		a, err := st.CreateAutomation(ctx, domain.Automation{
			ID: "old", Target: input.Target, ApprovalMode: input.ApprovalMode, Harness: h, Kind: input.Kind, Enabled: true,
			DisplayName: "old", Prompt: "test", RRuleText: "FREQ=DAILY", Timezone: "UTC", NextRunAt: now, CreatedAt: now, UpdatedAt: now,
		})
		require.NoError(t, err)
		_, _, err = st.CreateAutomationRun(ctx, domain.AutomationRun{ID: "queued", AutomationID: a.ID, ScheduledFor: now, Status: domain.AutomationRunPending, CreatedAt: now, UpdatedAt: now})
		require.NoError(t, err)
		require.Error(t, svc.Tick(ctx, now))
		run, found, err := st.GetAutomationRun(ctx, "queued")
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, domain.AutomationRunFailed, run.Status)
		require.False(t, started.Load(), "unsupported policy reached the Build/Plan provider")
		require.Nil(t, run.SessionID)
	})
	t.Run("ordinary Chat", func(t *testing.T) {
		rec, _, _, err := sessions.Spawn(ctx, ports.SpawnConfig{
			Harness: h, Kind: domain.KindWorker, TaskType: domain.TaskPlanning, RequestedMode: domain.SessionModeChat,
			Prompt: "interactive", ExpectedApprovalMode: input.ApprovalMode,
			AgentConfig: ports.AgentConfig{Permissions: input.ApprovalMode},
		})
		require.NoError(t, err)
		defer sessions.runtime.StopTaskChat(ctx, rec.ID)
		select {
		case <-sent:
		case <-time.After(3 * time.Second):
			t.Fatal("ordinary Build/Plan conversation did not receive the prompt")
		}
	})
}

// No client is connected after either request. Exercise both workspace
// adapters, the ordinary account binding and the actual persisted Chat turns.
func TestManualAndRetryChatEvidence(t *testing.T) {
	for _, project := range []bool{false, true} {
		t.Run(map[bool]string{false: "standalone", true: "project"}[project], func(t *testing.T) {
			ctx := t.Context()
			st := sqlitetest.MustOpen(t)
			input := scheduledTestInput(t, st, project)
			input.Enabled, input.AccountID = new(bool), "chosen"
			home := t.TempDir()
			require.NoError(t, st.CreateAgentAccount(ctx, domain.AgentAccount{ID: input.AccountID, Provider: domain.AgentAccountProviderCodex,
				Home: home, Email: "work@example.test", CreatedAt: time.Now()}))
			provider := &fixtureCodex{agentaccount.Codex{DeviceHome: t.TempDir()}}
			accounts := agentaccounts.New(st, []ports.AgentAccountProviderCLI{provider}, t.TempDir(), nil, slog.Default())
			started := make(chan ports.ChatStartConfig, 2)
			sessions := standaloneSessions(st, t.TempDir(), scheduledDriver{generate: func(_ context.Context, cfg ports.ChatStartConfig, _ string) (string, error) {
				started <- cfg
				if cfg.Effort == "low" {
					return "", errors.New("first attempt failed")
				}
				return "retried", nil
			}})
			sessions.manager.SetAgentAccounts(accounts)
			svc := automation.New(automation.Deps{Store: st, Spawner: sessions, Agents: sessions.manager})
			a, err := svc.Create(ctx, input)
			require.NoError(t, err)
			invoke := func(action string, previous *domain.AutomationRun) automation.RunDetail {
				t.Helper()
				cmd := domain.AutomationControl{Action: action, AutomationID: a.ID, ExpectedRevision: a.Revision}
				if previous != nil {
					cmd.RunID, cmd.ExpectedAttempt = previous.ID, &previous.AttemptCount
				}
				result, err := svc.Control(ctx, action, cmd)
				require.NoError(t, err)
				require.NoError(t, svc.Tick(ctx, time.Now().UTC()))
				var cfg ports.ChatStartConfig
				select {
				case cfg = <-started:
				case <-time.After(3 * time.Second):
					t.Fatal("no Chat turn")
				}
				require.Equal(t, home, cfg.Env["CODEX_HOME"])
				waitTurn(t, st, cfg.SessionID)
				require.NoError(t, svc.Reconcile(ctx))
				detail, err := svc.Detail(ctx, a.ID, result.Run.ID)
				require.NoError(t, err)
				require.NotNil(t, detail.Turn)
				require.Equal(t, input.AccountID, detail.Version.AccountID)
				require.Equal(t, input.ApprovalMode, detail.Turn.EffectiveApprovalMode)
				require.Equal(t, cfg.SessionID, detail.Turn.SessionID)
				turn, err := st.TurnByID(ctx, detail.Turn.TurnID)
				require.NoError(t, err)
				require.Equal(t, cfg.SessionID, turn.HandledBySessionID)
				return detail
			}
			first := invoke(domain.AutomationRunNow, nil)
			require.Equal(t, "failed", first.Turn.Outcome)
			effort := "high"
			a, err = svc.Update(ctx, a.ID, automation.UpdateInput{RequestID: "edit", ExpectedRevision: &a.Revision, Effort: &effort})
			require.NoError(t, err)
			retry := invoke(domain.AutomationRetryRun, &first.Run)
			require.Equal(t, "retried", retry.Turn.Answer)
			require.NotEqual(t, first.Turn.TurnID, retry.Turn.TurnID)
			require.Contains(t, retry.Run.RetryContext.ChangedFields, "effort")
			original, err := svc.Detail(ctx, a.ID, first.Run.ID)
			require.NoError(t, err)
			require.Equal(t, first, original)
		})
	}
}

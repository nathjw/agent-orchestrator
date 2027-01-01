package daemon

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agentaccount"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/agentaccounts"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func (d scheduledDriver) ForkIntoHost(ctx context.Context, id, turn string, cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
	if !d.checkpoint || !cfg.VerifyCheckpoint || cfg.Source == nil || cfg.Source.ProviderConversationID != id || turn != cfg.Source.ProviderTurnID || turn != "opening" && turn != "compact" {
		return nil, ports.ErrChatCapabilityUnavailable
	}
	return d.Start(ctx, cfg)
}
func (c *scheduledConversation) CheckpointIdentity() (string, string) {
	return domain.CheckpointLoginFingerprint("work@example.test"), c.cfg.Model
}

func checkpointAccounts(t *testing.T, st *sqlite.Store) *agentaccounts.Service {
	t.Helper()
	provider := &fixtureCodex{agentaccount.Codex{DeviceHome: t.TempDir()}}
	return agentaccounts.New(st, []ports.AgentAccountProviderCLI{provider}, t.TempDir(), nil, slog.Default())
}

func TestAutomationConversation(t *testing.T) {
	for _, project := range []bool{true, false} {
		t.Run(fmt.Sprintf("project=%v", project), func(t *testing.T) {
			ctx := t.Context()
			root, mem, home := t.TempDir(), t.TempDir(), t.TempDir()
			st, err := sqlitetest.Open(root)
			require.NoError(t, err)
			input := standaloneInput()
			input.ContinueConversation = true
			input.AccountID = "chosen"
			input.UseMemories = project
			var writer string
			if project {
				input.MemoryScope = "project"
				input.ProjectID, input.Target = "p", domain.AutomationWorktree
				input.CheckpointName = "cursor.txt"
				repo := filepath.Join(t.TempDir(), "human")
				_, writer = worktreeRemote(t, repo)
				require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: repo, RegisteredAt: time.Now(), Config: domain.ProjectConfig{MemoryDirectory: mem}}))
			}
			require.NoError(t, os.WriteFile(filepath.Join(mem, "MEMORY.md"), []byte("current memory index"), 0600))
			require.NoError(t, st.CreateAgentAccount(ctx, domain.AgentAccount{ID: "chosen", Provider: domain.AgentAccountProviderCodex, Home: home, Email: "work@example.test", CreatedAt: time.Now()}))
			now := time.Now().UTC().Truncate(time.Minute)
			// A persistent provider fixture keyed only by independent thread ID.
			history := map[string]string{}
			start := func() checkpointRuntime {
				return startCheckpointFixture(t, ctx, root, mem, st, &now, func(d *scheduledDriver) { d.checkpoint = true })
			}
			host := start()
			defer func() { host.close() }()
			a, err := host.svc.Create(ctx, input)
			require.NoError(t, err)
			now = a.NextRunAt
			base := "automations/" + string(a.ID)
			preview := fmt.Sprintf(`{"automationId":%q}`, a.ID)
			require.Contains(t, scheduleRequest(t, host.router, "POST", "automations/preview", preview, 200, nil), "Provider context limits")
			var first *domain.ConversationCheckpointRef
			var committed string
			firstAnswer := strings.Repeat("x", 17<<10) + "saffron"
			for i := range 4 {
				require.NoError(t, host.svc.Tick(ctx, now))
				var launch checkpointLaunch
				select {
				case launch = <-host.calls:
				case <-time.After(4 * time.Second):
					page, _ := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
					t.Fatalf("no invocation %d: %+v", i, page)
				}
				c := launch.cfg
				require.True(t, c.VerifyCheckpoint && c.CheckLaunchApproval)
				require.Equal(t, home, c.Env["CODEX_HOME"])
				require.Equal(t, input.ApprovalMode, c.Permissions)
				rec, err := host.sessions.GetRecord(ctx, c.SessionID)
				require.NoError(t, err)
				require.Equal(t, input.Harness, rec.Harness)
				require.Equal(t, input.Model, c.Model)
				wantMemories := input.UseMemories
				if i > 0 {
					wantMemories = !wantMemories
				}
				require.Equal(t, wantMemories, rec.UseMemories)
				if rec.UseMemories {
					require.Contains(t, c.SystemPrompt, "current memory index")
				} else {
					require.NotContains(t, c.SystemPrompt, "current memory index")
				}
				require.NoFileExists(t, filepath.Join(c.WorkspacePath, "untracked"))
				require.NoDirExists(t, filepath.Join(c.WorkspacePath, ".ao"))
				require.NoError(t, os.WriteFile(filepath.Join(c.WorkspacePath, "untracked"), []byte("secret"), 0600))
				if project {
					tracked, err := os.ReadFile(filepath.Join(c.WorkspacePath, "tracked"))
					require.NoError(t, err)
					if i == 0 {
						require.Equal(t, "first", string(tracked))
						registerCheckpointArtifact(t, ctx, c, rec.Metadata.ArtifactDir, "cursor.txt", "allowed", 200)
					} else {
						require.Equal(t, "changed", string(tracked))
						data, err := os.ReadFile(filepath.Join(c.WorkspacePath, ".ao-checkpoint", "cursor.txt"))
						require.NoError(t, err)
						require.Equal(t, "allowed", string(data))
					}
				} else {
					require.NoDirExists(t, filepath.Join(c.WorkspacePath, ".ao-checkpoint"))
				}
				var prior string
				if i == 0 {
					require.Nil(t, c.Source)
				} else {
					require.NotNil(t, c.Source)
					require.Equal(t, committed, c.Source.HistoryDigest)
					require.NotEqual(t, rec.Metadata.ProviderConversationID, c.Source.ProviderConversationID)
					prior = history[c.Source.ProviderConversationID]
					require.Contains(t, prior, "saffron")
					require.NotContains(t, prior, "failed guess")
					require.Contains(t, launch.brief, "edited task")
					require.NotContains(t, launch.brief, "saffron")
				}
				answer := "saffron"
				if i == 0 {
					answer = firstAnswer
				} else if i == 1 {
					answer = ""
				}
				history[rec.Metadata.ProviderConversationID] = prior + answer
				if i == 1 {
					history[rec.Metadata.ProviderConversationID] += "failed guess"
				}
				if i == 3 {
					scheduleRequest(t, host.router, "POST", base+"/reset-checkpoint", `{"requestId":"reset","expectedRevision":2,"expectedGeneration":3}`, 200, nil)
				}
				host.answers <- answer
				waitTurn(t, st, c.SessionID)
				require.NoError(t, host.svc.Reconcile(ctx))
				require.NoDirExists(t, c.WorkspacePath)
				var detail controllers.AutomationRunDetailResponse
				scheduleRequest(t, host.router, "GET", base+"/runs/"+string(*rec.AutomationRunID), "", 200, &detail)
				m := detail.Run.Checkpoint
				require.NotNil(t, m)
				require.True(t, detail.Settings.ContinueConversation)
				if m.Status == "saved" {
					committed = domain.ExtendCheckpointHistory(committed, launch.brief, domain.CheckpointDigest(answer))
				}
				switch i {
				case 0:
					require.True(t, detail.Turn.Truncated)
					require.NotContains(t, detail.Turn.Answer, "saffron")
					first = m.ConversationOutput
					require.NotNil(t, first)
					require.Equal(t, "chosen", first.AccountID)
					require.Equal(t, c.SessionID, first.SessionID)
					require.Equal(t, detail.Turn.TurnID, first.TurnID)
					require.Equal(t, "saved", m.Status)
					if project {
						advanceAutomationMain(t, writer, "changed")
					}
					host.close()
					st, err = sqlite.OpenPreMigrated(root)
					require.NoError(t, err)
					host = start()
					scheduleRequest(t, host.router, "POST", "automations/preview", fmt.Sprintf(`{"automationId":%q,"model":"other"}`, a.ID), 409, nil)
					require.Contains(t, scheduleRequest(t, host.router, "PATCH", base, `{"requestId":"login","expectedRevision":1,"confirmCheckpointGeneration":1,"accountId":"other"}`, 409, nil), "CONVERSATION_INCOMPATIBLE")
					change := `"useMemories":false`
					if !project {
						change = `"useMemories":true,"memoryScope":"host"`
					}
					scheduleRequest(t, host.router, "PATCH", base, `{"requestId":"edit","expectedRevision":1,"confirmCheckpointGeneration":1,"prompt":"edited task",`+change+`}`, 200, nil)
				case 1:
					require.Equal(t, "failed", m.Status)
					require.Nil(t, m.ConversationOutput)
					require.Equal(t, first, m.ConversationInput)
				case 2:
					require.Equal(t, first, m.ConversationInput)
					require.Equal(t, "saved", m.Status)
					require.NotEqual(t, first, m.ConversationOutput)
				case 3:
					require.Equal(t, "superseded", m.Status)
					current, err := host.svc.Get(ctx, a.ID)
					require.NoError(t, err)
					require.Nil(t, current.CheckpointHead.ConversationInput)
				}
				now = now.Add(time.Minute)
			}
		})
	}
}

func TestAutomationConversationWorkspaceChange(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	now := time.Now().UTC()
	host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now, func(d *scheduledDriver) { d.checkpoint = true })
	defer host.close()
	repo := filepath.Join(t.TempDir(), "human")
	worktreeRemote(t, repo)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: repo, RegisteredAt: now}))
	input := standaloneInput()
	input.ContinueConversation = true
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	now = a.NextRunAt
	require.NoError(t, host.svc.Tick(ctx, now))
	first := <-host.calls
	host.answers <- "standalone history"
	waitTurn(t, st, first.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
	current, err := host.svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.NotNil(t, current.CheckpointHead.ConversationInput)

	base := "automations/" + string(a.ID)
	preview := fmt.Sprintf(`{"automationId":%q,"target":"worktree","projectId":"p"}`, a.ID)
	require.Contains(t, scheduleRequest(t, host.router, "POST", "automations/preview", preview, 200, nil), "starts empty")
	move := `{"requestId":"move","expectedRevision":1,"target":"worktree","projectId":"p"`
	scheduleRequest(t, host.router, "PATCH", base, move+`}`, 409, nil)
	var moved controllers.AutomationEnvelope
	scheduleRequest(t, host.router, "PATCH", base, move+`,"confirmCheckpointGeneration":1}`, 200, &moved)
	require.True(t, moved.Automation.ContinueConversation)
	require.Equal(t, "empty", moved.Automation.Checkpoint.Status)
	require.Nil(t, moved.Automation.Checkpoint.ConversationInput)
	now = now.Add(time.Minute)
	require.NoError(t, host.svc.Tick(ctx, now))
	next := <-host.calls
	require.True(t, next.cfg.VerifyCheckpoint)
	require.Nil(t, next.cfg.Source)
	require.FileExists(t, filepath.Join(next.cfg.WorkspacePath, "tracked"))
	host.answers <- "project history"
	waitTurn(t, st, next.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
}

func TestAutomationConversationCapability(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	now := time.Now().UTC()
	host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now)
	defer host.close()
	agent := host.sessions.manager.AutomationAgent(ctx, "", domain.HarnessCodex)
	require.False(t, agent.ContinueConversation)
	require.NotEmpty(t, agent.ContinuationUnavailable)
	require.Empty(t, agent.Unavailable)
	input := standaloneInput()
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	require.Contains(t, scheduleRequest(t, host.router, "POST", "automations/preview", fmt.Sprintf(`{"automationId":%q,"continueConversation":true}`, a.ID), 400, nil), "CONTINUATION_UNAVAILABLE")
	require.NoError(t, host.svc.Tick(ctx, a.NextRunAt))
	launch := <-host.calls
	require.False(t, launch.cfg.VerifyCheckpoint)
	host.answers <- "done"
	waitTurn(t, st, launch.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
}

// Exercise a second driver's policy choices through the common capability.
// Production ACP drivers do not currently advertise an anchored host fork.
func TestAutomationConversationPolicyReductionAndSourceLoss(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	now := time.Now().UTC()
	host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now, func(d *scheduledDriver) {
		d.checkpoint = true
		d.harness = domain.HarnessDeepSeek
		d.unattendedAuto = true
	})
	defer host.close()
	input := standaloneInput()
	input.Harness = domain.HarnessDeepSeek
	input.ApprovalMode = domain.PermissionModeBypassPermissions
	input.ContinueConversation = true
	input.CheckpointName = "cursor.txt"
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	base := "automations/" + string(a.ID)
	now = a.NextRunAt
	var last domain.SessionID
	for i, mode := range []domain.PermissionMode{domain.PermissionModeBypassPermissions, domain.PermissionModeAuto} {
		require.NoError(t, host.svc.Tick(ctx, now))
		launch := <-host.calls
		c := launch.cfg
		require.Equal(t, mode, c.Permissions)
		rec, err := host.sessions.GetRecord(ctx, c.SessionID)
		require.NoError(t, err)
		require.Equal(t, input.Harness, rec.Harness)
		if i == 0 {
			registerCheckpointArtifact(t, ctx, c, rec.Metadata.ArtifactDir, "cursor.txt", "file only", 200)
		} else {
			require.NotNil(t, c.Source)
			require.NotContains(t, launch.brief, "bypass-permissions")
			require.Contains(t, launch.brief, `"approvalMode":"auto"`)
		}
		host.answers <- "done"
		waitTurn(t, st, c.SessionID)
		require.NoError(t, host.svc.Reconcile(ctx))
		if i == 0 {
			scheduleRequest(t, host.router, "PATCH", base, `{"requestId":"interactive","expectedRevision":1,"confirmCheckpointGeneration":1,"approvalMode":"accept-edits"}`, 400, nil)
			scheduleRequest(t, host.router, "PATCH", base, `{"requestId":"reduce","expectedRevision":1,"confirmCheckpointGeneration":1,"approvalMode":"auto"}`, 200, nil)
		}
		now = now.Add(time.Minute)
		last = c.SessionID
	}
	require.NoError(t, host.sessions.manager.DeleteSession(ctx, last, false))
	current, err := host.svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "missing", current.CheckpointHead.Status)
	require.Contains(t, scheduleRequest(t, host.router, "POST", "automations/preview", fmt.Sprintf(`{"automationId":%q}`, a.ID), 409, nil), "CHECKPOINT_MISSING")
	require.NoError(t, host.svc.Tick(ctx, now))
	require.Empty(t, host.calls)
	page, err := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
	require.NoError(t, err)
	require.Equal(t, "missing", page.Items[0].Checkpoint.Status)
	require.Nil(t, page.Items[0].SessionID)
	scheduleRequest(t, host.router, "PATCH", base, `{"requestId":"file-only","expectedRevision":2,"confirmCheckpointGeneration":3,"continueConversation":false}`, 200, nil)
	now = now.Add(time.Minute)
	require.NoError(t, host.svc.Tick(ctx, now))
	launch := <-host.calls
	require.Nil(t, launch.cfg.Source)
	data, err := os.ReadFile(filepath.Join(launch.cfg.WorkspacePath, ".ao-checkpoint", "cursor.txt"))
	require.NoError(t, err)
	require.Equal(t, "file only", string(data))
	host.answers <- "fresh"
	waitTurn(t, st, launch.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
}

func TestAutomationConversationRevokedDuringLaunch(t *testing.T) {
	for _, scenario := range []string{"reset", "driver changed", "pending request"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			root, mem := t.TempDir(), t.TempDir()
			st, err := sqlitetest.Open(root)
			require.NoError(t, err)
			now := time.Now().UTC()
			host := startCheckpointFixture(t, ctx, root, mem, st, &now, func(d *scheduledDriver) { d.checkpoint = true })
			input := standaloneInput()
			input.ContinueConversation = true
			a, err := host.svc.Create(ctx, input)
			require.NoError(t, err)
			now = a.NextRunAt
			require.NoError(t, host.svc.Tick(ctx, now))
			launch := <-host.calls
			host.answers <- "fact"
			waitTurn(t, st, launch.cfg.SessionID)
			require.NoError(t, host.svc.Reconcile(ctx))
			host.close()
			st, err = sqlite.OpenPreMigrated(root)
			require.NoError(t, err)
			now = now.Add(time.Minute)
			var reset bool
			denied := make(chan string, 1)
			host = startCheckpointFixture(t, ctx, root, mem, st, &now, func(d *scheduledDriver) {
				d.checkpoint = scenario != "driver changed"
				if scenario == "pending request" {
					d.deny = denied
				}
				if scenario == "reset" {
					d.onStart = func(ctx context.Context, c ports.ChatStartConfig) error {
						if c.Source == nil {
							return domain.ErrSessionChanged
						}
						generation := int64(1)
						_, err := host.svc.Control(ctx, "reset", domain.AutomationControl{AutomationID: a.ID, ExpectedRevision: 1, Action: domain.AutomationResetCheckpoint, ExpectedGeneration: &generation})
						reset = err == nil
						return err
					}
				}
			})
			defer host.close()
			if scenario == "pending request" {
				require.NoError(t, host.svc.Tick(ctx, now))
				select {
				case decision := <-denied:
					require.Equal(t, "no", decision)
				case <-time.After(2 * time.Second):
					t.Fatal("approval remained unresolved")
				}
				require.Eventually(t, func() bool {
					if host.svc.Reconcile(ctx) != nil {
						return false
					}
					page, err := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
					return err == nil && page.Items[0].Status == domain.AutomationRunFailed
				}, 5*time.Second, 10*time.Millisecond)
			} else {
				require.Error(t, host.svc.Tick(ctx, now))
			}
			require.Empty(t, host.calls)
			current, err := host.svc.Get(ctx, a.ID)
			require.NoError(t, err)
			if scenario == "reset" {
				require.True(t, reset)
				require.Nil(t, current.CheckpointHead.ConversationInput)
			} else {
				require.Equal(t, launch.cfg.SessionID, current.CheckpointHead.ConversationInput.SessionID)
			}
		})
	}
}

type checkpointProvider struct {
	*fixtureCodex
	email string
}

func (d *checkpointProvider) Identity(context.Context, string) (domain.AgentAccountIdentityCheck, error) {
	return domain.AgentAccountIdentityCheck{Email: d.email, SignedIn: d.email != "", LoggedIn: true}, nil
}

func TestAutomationConversationAPIKeyDefault(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	now := time.Now().UTC()
	host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now, func(d *scheduledDriver) { d.checkpoint = true })
	defer host.close()
	// Codex reports an API key as logged in without a ChatGPT subscription.
	provider := &checkpointProvider{fixtureCodex: &fixtureCodex{agentaccount.Codex{DeviceHome: t.TempDir()}}}
	host.sessions.manager.SetAgentAccounts(agentaccounts.New(st, []ports.AgentAccountProviderCLI{provider}, t.TempDir(), nil, slog.Default()))
	const settings = `"target":"standalone","harness":"codex","approvalMode":"default","model":"model","effort":"low","rrule":"FREQ=MINUTELY","timezone":"UTC"`
	const create = `"displayName":"Daily","kind":"worker","prompt":"summarize",`
	t.Run("preview", func(t *testing.T) {
		body := scheduleRequest(t, host.router, "POST", "automations/preview", `{"continueConversation":true,`+settings+`}`, 400, nil)
		require.Contains(t, body, "CONTINUATION_UNAVAILABLE")
	})
	t.Run("create", func(t *testing.T) {
		body := scheduleRequest(t, host.router, "POST", "automations", `{"requestId":"continue","continueConversation":true,`+create+settings+`}`, 400, nil)
		require.Contains(t, body, "CONTINUATION_UNAVAILABLE")
	})
	t.Run("fresh", func(t *testing.T) {
		scheduleRequest(t, host.router, "POST", "automations/preview", `{`+settings+`}`, 200, nil)
		var created controllers.AutomationEnvelope
		scheduleRequest(t, host.router, "POST", "automations", `{"requestId":"fresh",`+create+settings+`}`, 201, &created)
		a, err := host.svc.Get(ctx, domain.AutomationID(created.Automation.ID))
		require.NoError(t, err)
		require.NoError(t, host.svc.Tick(ctx, a.NextRunAt))
		launch := <-host.calls
		require.False(t, launch.cfg.VerifyCheckpoint)
		host.answers <- "done"
		waitTurn(t, st, launch.cfg.SessionID)
		require.NoError(t, host.svc.Reconcile(ctx))
		page, err := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
		require.NoError(t, err)
		require.Len(t, page.Items, 1)
		require.Equal(t, domain.AutomationRunCompleted, page.Items[0].Status)
	})
}

func TestAutomationConversationSavedLoginBeforeFirstRun(t *testing.T) {
	for _, change := range []string{"warm cache", "at provider open"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			st, err := sqlitetest.Open(root)
			require.NoError(t, err)
			now := time.Now().UTC()
			host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now, func(d *scheduledDriver) { d.checkpoint = true })
			defer host.close()
			saved := domain.AgentAccount{ID: "chosen", Provider: domain.AgentAccountProviderCodex, Home: t.TempDir(), Email: "chosen@example.test", CreatedAt: now}
			require.NoError(t, st.CreateAgentAccount(ctx, saved))
			require.NoError(t, st.SetAgentAccountDefault(ctx, saved.Provider, saved.ID))
			provider := &checkpointProvider{&fixtureCodex{agentaccount.Codex{DeviceHome: t.TempDir()}}, "CHOSEN@example.test"}
			accounts := agentaccounts.New(st, []ports.AgentAccountProviderCLI{provider}, t.TempDir(), nil, slog.Default())
			host.sessions.manager.SetAgentAccounts(accounts)
			input := standaloneInput()
			input.ContinueConversation = true
			input.AccountID = saved.ID
			a, err := host.svc.Create(ctx, input)
			require.NoError(t, err)
			require.Nil(t, a.CheckpointHead.ConversationInput)
			preview := fmt.Sprintf(`{"automationId":%q}`, a.ID)
			scheduleRequest(t, host.router, "POST", "automations/preview", preview, 200, nil)
			// The driver reports work@example.test when the provider opens.
			// Change the account probe too for the warm-cache case only.
			if change == "warm cache" {
				provider.email = "work@example.test"
				require.NoError(t, accounts.ValidateAccount(ctx, input.Harness, saved.ID))
				for _, id := range []string{saved.ID, ""} {
					account, login, err := accounts.CheckpointLogin(ctx, input.Harness, id)
					require.ErrorIs(t, err, ports.ErrAgentAccountSignedOut)
					require.Empty(t, account)
					require.Empty(t, login)
				}
				body := scheduleRequest(t, host.router, "POST", "automations/preview", preview, 400, nil)
				require.Contains(t, body, "CONTINUATION_UNAVAILABLE")
				require.NotContains(t, body, provider.email)
				input.RequestID = "another"
				_, err = host.svc.Create(ctx, input)
				require.Error(t, err)
			}
			now = a.NextRunAt
			require.Error(t, host.svc.Tick(ctx, now))
			require.Empty(t, host.calls)
			page, err := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
			require.NoError(t, err)
			require.Len(t, page.Items, 1)
			require.Equal(t, domain.AutomationRunFailed, page.Items[0].Status)
			if change == "warm cache" {
				require.Nil(t, page.Items[0].SessionID)
			}
			current, err := host.svc.Get(ctx, a.ID)
			require.NoError(t, err)
			require.Nil(t, current.CheckpointHead.ConversationInput)
		})
	}
}

func TestAutomationConversationDeviceLoginChanged(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	st, err := sqlitetest.Open(root)
	require.NoError(t, err)
	now := time.Now().UTC()
	host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now, func(d *scheduledDriver) { d.checkpoint = true })
	defer host.close()
	provider := &checkpointProvider{&fixtureCodex{agentaccount.Codex{DeviceHome: t.TempDir()}}, "work@example.test"}
	accounts := agentaccounts.New(st, []ports.AgentAccountProviderCLI{provider}, t.TempDir(), nil, slog.Default())
	host.sessions.manager.SetAgentAccounts(accounts)
	input := standaloneInput()
	input.ContinueConversation = true
	a, err := host.svc.Create(ctx, input)
	require.NoError(t, err)
	now = a.NextRunAt
	require.NoError(t, host.svc.Tick(ctx, now))
	launch := <-host.calls
	host.answers <- "fact"
	waitTurn(t, st, launch.cfg.SessionID)
	require.NoError(t, host.svc.Reconcile(ctx))
	current, err := host.svc.Get(ctx, a.ID)
	require.NoError(t, err)
	require.Equal(t, "device-codex", current.CheckpointHead.ConversationInput.AccountID)
	preview := fmt.Sprintf(`{"automationId":%q}`, a.ID)
	scheduleRequest(t, host.router, "POST", "automations/preview", preview, 200, nil)
	provider.email = "different@example.test"
	id, err := accounts.NewSessionAccountID(ctx, input.Harness)
	require.NoError(t, err)
	require.Equal(t, "device-codex", id)
	t.Run("preview", func(t *testing.T) {
		body := scheduleRequest(t, host.router, "POST", "automations/preview", preview, 409, nil)
		require.Contains(t, body, "CONVERSATION_INCOMPATIBLE")
		require.NotContains(t, body, provider.email)
	})
	t.Run("save", func(t *testing.T) {
		body := scheduleRequest(t, host.router, "PATCH", "automations/"+string(a.ID), `{"requestId":"changed","expectedRevision":1,"confirmCheckpointGeneration":1,"prompt":"edited task"}`, 409, nil)
		require.Contains(t, body, "CONVERSATION_INCOMPATIBLE")
	})
}

func TestAutomationConversationIneligibleTurn(t *testing.T) {
	for _, reason := range []string{"rerouted", "compacted"} {
		t.Run(reason, func(t *testing.T) {
			ctx := t.Context()
			root := t.TempDir()
			st, err := sqlitetest.Open(root)
			require.NoError(t, err)
			now := time.Now().UTC()
			host := startCheckpointFixture(t, ctx, root, t.TempDir(), st, &now, func(d *scheduledDriver) { d.checkpoint = true })
			defer host.close()
			input := standaloneInput()
			input.ContinueConversation = true
			a, err := host.svc.Create(ctx, input)
			require.NoError(t, err)
			now = a.NextRunAt
			require.NoError(t, host.svc.Tick(ctx, now))
			first := <-host.calls
			host.answers <- "fact"
			waitTurn(t, st, first.cfg.SessionID)
			require.NoError(t, host.svc.Reconcile(ctx))
			saved, err := host.svc.Get(ctx, a.ID)
			require.NoError(t, err)
			require.NotNil(t, saved.CheckpointHead.ConversationInput)
			now = now.Add(time.Minute)
			require.NoError(t, host.svc.Tick(ctx, now))
			second := <-host.calls
			c, err := st.ConversationForSession(ctx, second.cfg.SessionID)
			require.NoError(t, err)
			if reason == "rerouted" {
				require.NoError(t, st.RecordModelReroute(ctx, c.ID, domain.ConversationModelReroute{FromModel: input.Model, ToModel: "replacement", ProviderTurnID: "opening", At: now}))
			} else {
				require.NoError(t, st.MarkCompacted(ctx, c.ID, now))
			}
			host.answers <- "otherwise successful"
			waitTurn(t, st, second.cfg.SessionID)
			err = host.svc.Reconcile(ctx)
			page, readErr := host.svc.Runs(ctx, domain.AutomationRunFilter{AutomationID: a.ID})
			require.NoError(t, readErr)
			run := page.Items[0]
			require.Equal(t, "checkpoint-ineligible", run.Stage)
			require.NoError(t, err)
			require.Equal(t, domain.AutomationRunFailed, run.Status)
			require.Contains(t, run.ErrorMessage, reason)
			require.NotContains(t, run.ErrorMessage, "Retry finalization")
			current, err := host.svc.Get(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, saved.CheckpointHead, current.CheckpointHead)
			scheduleRequest(t, host.router, "POST", fmt.Sprintf("automations/%s/runs/%s/retry-finalization", a.ID, run.ID), `{"requestId":"retry","expectedRevision":1,"expectedGeneration":1,"expectedAttempt":1}`, 409, nil)
		})
	}
}

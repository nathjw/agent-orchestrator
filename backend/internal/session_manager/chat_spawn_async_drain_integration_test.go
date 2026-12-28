package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/lifecycle"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	browsersvc "github.com/aoagents/agent-orchestrator/backend/internal/service/browser"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/stretchr/testify/require"
)

type rejectingQueuedConversation struct{ *integrationChatConversation }

func (*rejectingQueuedConversation) SendTurn(context.Context, ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	return ports.ChatTurnRef{}, errors.New("provider rejected queued turn")
}

type realQueueDrainLauncher struct{ integrationChatLauncher }

type failedClientRequestCommitStore struct{ *sqlite.Store }

func (*failedClientRequestCommitStore) CommitClientRequestSession(context.Context, domain.SessionID) error {
	return errors.New("first agent startup interrupted before request commit")
}

func (l realQueueDrainLauncher) QueueChatPrompt(ctx context.Context, id domain.SessionID, text string) (string, error) {
	turn, err := l.service.QueueUserMessage(ctx, id, ports.ChatUserMessage{Text: text, Origin: domain.MessageOriginHuman})
	return turn.ID, err
}

func (l realQueueDrainLauncher) DrainChatQueue(ctx context.Context, id domain.SessionID) error {
	return l.service.DrainQueued(ctx, id)
}

func TestIncompleteClientRequestAfterStartupCrashDoesNotReplayOpeningPrompt(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	st := sqlitetest.MustOpenAt(t, dataDir)
	if err := st.UpsertProject(ctx, domain.ProjectRecord{
		ID: string(chatTestProject), Path: dataDir, Config: testRoleAgents(), RegisteredAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	provider := newIntegrationChatConversation("provider-thread")
	var nextID atomic.Int64
	newChat := func() *chatsvc.Service {
		return chatsvc.New(chatsvc.Options{
			Store: st, Sessions: st,
			Drivers: integrationChatRegistry{domain.HarnessCodex: integrationChatDriver{
				harness: domain.HarnessCodex,
				start:   func() ports.ChatConversation { return provider },
			}},
			Log:   slog.New(slog.DiscardHandler),
			NewID: func() string { return fmt.Sprintf("startup-crash-%d", nextID.Add(1)) },
		})
	}
	firstChat := newChat()
	t.Cleanup(func() { firstChat.StopAll(context.Background()) })
	first := New(Deps{
		Runtime: &fakeRuntime{}, Agents: fakeAgents{}, Workspace: &fakeWorkspace{path: t.TempDir()},
		Store: &failedClientRequestCommitStore{st}, Messenger: &fakeMessenger{},
		Chat:      realQueueDrainLauncher{integrationChatLauncher{service: firstChat}},
		Lifecycle: lifecycle.New(st, nil), DataDir: dataDir,
		LookPath: func(string) (string, error) { return "/bin/true", nil },
		Logger:   slog.New(slog.DiscardHandler),
	})
	first.browserCapabilities = browsersvc.NewAuthority()
	first.runBackground = func(func()) {} // daemon dies before its scheduled startup runs
	cfg := planningChatSpawnConfig("opening brief")
	cfg.ClientRequestID, cfg.ClientRequestHash = "draft-1", "v1:opening brief"
	if _, _, _, err := first.Spawn(ctx, cfg); !errors.Is(err, ErrSpawnCommit) {
		t.Fatalf("first create error = %v, want commit interruption", err)
	}
	rec, found, err := st.GetSessionByClientRequestID(ctx, cfg.ClientRequestID)
	if err != nil || !found || rec.ClientRequestCommitted {
		t.Fatalf("interrupted request = %+v, found=%v, err=%v", rec, found, err)
	}
	conversation, err := st.ConversationForSession(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := st.LoadConversationSnapshot(ctx, conversation.ID)
	if err != nil || len(queued.Turns) != 1 || queued.Turns[0].State != domain.TurnStateQueued || len(queued.Messages) != 1 {
		t.Fatalf("opening prompt before recovery: turns=%+v messages=%+v err=%v", queued.Turns, queued.Messages, err)
	}

	secondChat := newChat()
	t.Cleanup(func() { secondChat.StopAll(context.Background()) })
	second := New(Deps{
		Runtime: &fakeRuntime{}, Agents: fakeAgents{}, Workspace: &fakeWorkspace{path: t.TempDir()},
		Store: st, Messenger: &fakeMessenger{},
		Chat:      realQueueDrainLauncher{integrationChatLauncher{service: secondChat}},
		Lifecycle: lifecycle.New(st, nil), DataDir: dataDir,
		LookPath: func(string) (string, error) { return "/bin/true", nil },
		Logger:   slog.New(slog.DiscardHandler),
	})
	second.browserCapabilities = browsersvc.NewAuthority()
	second.runBackground = func(work func()) { work() }
	if _, _, _, err := second.Spawn(ctx, cfg); !errors.Is(err, ErrClientRequestIncomplete) {
		t.Fatalf("same-key retry error = %v, want incomplete request", err)
	}
	if err := second.FailInterruptedProvisioning(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := second.ResumeAgentWithMode(ctx, rec.ID); err != nil {
		t.Fatalf("resume interrupted worker: %v", err)
	}
	if _, _, _, err := second.Spawn(ctx, cfg); !errors.Is(err, ErrClientRequestIncomplete) {
		t.Fatalf("same-key retry after recovery = %v, want incomplete request", err)
	}
	if err := secondChat.DrainQueued(ctx, rec.ID); err != nil {
		t.Fatal(err)
	}
	final, err := st.LoadConversationSnapshot(ctx, conversation.ID)
	if err != nil || len(final.Turns) != 1 || len(final.Messages) != 1 {
		t.Fatalf("opening prompt after recovery: turns=%+v messages=%+v err=%v", final.Turns, final.Messages, err)
	}
	provider.mu.Lock()
	defer provider.mu.Unlock()
	if len(provider.sent) != 1 || provider.sent[0].Text != "opening brief" {
		t.Fatalf("provider prompts after retry and queue drain = %+v, want opening brief once", provider.sent)
	}
}

// The real Chat service used to swallow its queued dispatch error and tell
// Session Manager the initial drain succeeded, leaving a failed brief in a
// session marked ready with no Retry banner.
func TestAsyncChatSpawnRealDrainFailureStaysRetryable(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	st := sqlitetest.MustOpenAt(t, dataDir)
	if err := st.UpsertProject(ctx, domain.ProjectRecord{
		ID: string(chatTestProject), Path: dataDir, Config: testRoleAgents(),
		RegisteredAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	retryConversation := newIntegrationChatConversation("provider-thread")
	nextChatID := 0
	service := chatsvc.New(chatsvc.Options{
		Store: st, Sessions: st,
		Drivers: integrationChatRegistry{domain.HarnessCodex: integrationChatDriver{
			harness: domain.HarnessCodex,
			start: func() ports.ChatConversation {
				return &rejectingQueuedConversation{newIntegrationChatConversation("provider-thread")}
			},
			resume: func() ports.ChatConversation { return retryConversation },
		}},
		Log: slog.New(slog.DiscardHandler), NewID: func() string {
			nextChatID++
			return fmt.Sprintf("chat-drain-%d", nextChatID)
		},
	})
	t.Cleanup(func() { service.StopAll(context.Background()) })
	m := New(Deps{
		Runtime: &fakeRuntime{}, Agents: fakeAgents{}, Workspace: &fakeWorkspace{path: t.TempDir()},
		Store: st, Messenger: &fakeMessenger{}, Chat: realQueueDrainLauncher{integrationChatLauncher{service: service}},
		Lifecycle: lifecycle.New(st, nil), DataDir: dataDir,
		LookPath: func(string) (string, error) { return "/bin/true", nil },
		Logger:   slog.New(slog.DiscardHandler),
	})
	m.browserCapabilities = browsersvc.NewAuthority()
	deferred := deferredBackground(m)
	rec, _, _, err := m.Spawn(ctx, planningChatSpawnConfig("opening brief"))
	if err != nil {
		t.Fatal(err)
	}
	(*deferred)[0]()
	conversation, err := st.ConversationForSession(ctx, rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := st.LoadConversationSnapshot(ctx, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Turns) != 1 || snapshot.Turns[0].State != domain.TurnStateFailed {
		t.Fatalf("provider dispatch was not exercised: turns = %+v", snapshot.Turns)
	}
	if len(snapshot.Messages) != 1 || snapshot.Messages[0].Text != "opening brief" {
		t.Fatalf("failed opening prompt is not visible for explicit retry: messages = %+v", snapshot.Messages)
	}
	stored, found, err := st.GetSession(ctx, rec.ID)
	if err != nil || !found {
		t.Fatalf("session: found=%v err=%v", found, err)
	}
	if stored.ProvisionState != domain.SessionProvisionFailed || !strings.Contains(stored.ProvisionError, "provider rejected queued turn") {
		t.Fatalf("failed opening turn left session state=%q error=%q; want retryable failure",
			stored.ProvisionState, stored.ProvisionError)
	}
	if _, err := m.ResumeAgentWithMode(ctx, rec.ID); err != nil {
		t.Fatalf("resume failed session before explicit turn retry: %v", err)
	}
	// SendTurn failed before returning a provider id, so automatic retry would
	// risk duplicate work if the provider actually accepted it. The visible
	// original remains available for an explicit user resend after recovery.
	if _, err := service.Send(ctx, rec.ID, ports.ChatUserMessage{
		Text: snapshot.Messages[0].Text, Origin: domain.MessageOriginHuman,
	}); err != nil {
		t.Fatalf("explicitly resend original brief: %v", err)
	}
	retryConversation.mu.Lock()
	defer retryConversation.mu.Unlock()
	if len(retryConversation.sent) != 1 || retryConversation.sent[0].Text != "opening brief" {
		t.Fatalf("explicit retry sent %+v, want original brief once", retryConversation.sent)
	}
}

func TestWorkflowChatRejectsReset(t *testing.T) {
	m, st, _, _, _ := archiveChatFixture(t)
	close(st.proceed)
	deferred := deferredBackground(m)
	cfg := asyncChatSpawnConfig("/clear")
	cfg.WorkflowRef = domain.ImplementationWorkflow
	_, _, _, err := m.Spawn(t.Context(), cfg)
	if !errors.Is(err, chatsvc.ErrChatResetCommand) || len(*deferred) != 0 {
		t.Fatalf("reset launch: %v, scheduled=%d", err, len(*deferred))
	}
	cfg.Prompt = "valid opening"
	rec, _, _, err := m.Spawn(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	(*deferred)[0]()
	if err = m.SendWorkflowBrief(t.Context(), rec.ID, cfg.Prompt, "valid"); err != nil {
		t.Fatal(err)
	}
}

func TestWorkflowChatInterfaceRoundTrip(t *testing.T) {
	ctx := t.Context()
	var provider *archiveChatConversation
	m, st, chat, _, _ := archiveChatFixture(t, func(i int, c *archiveChatConversation) ports.ChatConversation {
		if i == 2 {
			provider = c
		}
		return c
	})
	close(st.proceed)
	cfg := asyncChatSpawnConfig("opening")
	cfg.Async = false
	cfg.WorkflowRef = domain.ImplementationWorkflow
	rec, _, _, err := m.Spawn(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}

	// The interface fixture controls native history and process handoff.
	// Admission reads the same durable opening as the real Chat controller.
	manager, store, _, _, log := newTransitionManager(t, domain.SessionModeChat)
	useFastInterfaceTransitionTimings(manager)
	worker := store.sessions["session-1"]
	worker.ID, worker.WorkflowRef = rec.ID, rec.WorkflowRef
	store.sessions[rec.ID] = worker
	manager.store = struct {
		*transitionStore
		workflowOpeningStore
	}{store, st}
	status, err := manager.InterfaceTransitionStatus(ctx, rec.ID)
	if err != nil || status.Supported || !strings.Contains(status.Reason, "opening") {
		t.Fatalf("pending switch: %+v %v", status, err)
	}
	start := func(mode domain.SessionMode) (domain.SessionInterfaceTransition, error) {
		return manager.StartInterfaceTransition(ctx, rec.ID, mode, domain.SessionInterfaceTransitionInterrupt, domain.SessionInterfaceTransitionHistoryStrict)
	}
	if _, err = start(domain.SessionModeTUI); !errors.Is(err, ErrInterfaceHandoffUnsupported) || len(*log) != 0 {
		t.Fatal("premature switch", err)
	}
	if err = m.SendWorkflowBrief(ctx, rec.ID, "opening", "first"); err != nil {
		t.Fatal(err)
	}
	provider.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "provider-turn-1", TurnState: domain.TurnStateCompleted}
	awaitArchiveChat(t, func() bool {
		c, err := chat.Controller(rec.ID)
		return err == nil && c.State() == ports.ChatControllerReady
	})
	for _, mode := range []domain.SessionMode{domain.SessionModeTUI, domain.SessionModeChat} {
		if mode == domain.SessionModeChat {
			active := store.sessions[rec.ID]
			active.Metadata.AgentSessionIDLaunchID = active.Metadata.RuntimeLaunchID
			store.sessions[rec.ID] = active
		}
		tr, err := start(mode)
		if err != nil {
			t.Fatal(mode, err)
		}
		if done := awaitTransition(t, store, tr.ID); done.Phase != domain.SessionInterfaceTransitionCompleted {
			t.Fatal(mode, done.ErrorDetail)
		}
	}
	if _, pending, err := st.WorkflowChatOpening(ctx, rec.ID); pending || err != nil {
		t.Fatal("orphaned opening", pending, err)
	}
	next, err := chat.Send(ctx, rec.ID, ports.ChatUserMessage{Text: "next", Origin: domain.MessageOriginHuman})
	if err != nil || next.ProviderTurnID != "provider-turn-2" {
		t.Fatal("follow-up did not reach provider", next.ProviderTurnID, err)
	}
}

type trackedOpening struct {
	coordination.Messenger
	m *Manager
}

func (a trackedOpening) Spawn(ctx context.Context, cfg ports.SpawnConfig) (domain.Session, int, int, error) {
	rec, n, s, err := a.m.Spawn(ctx, cfg)
	return domain.Session{SessionRecord: rec}, n, s, err
}

func (a trackedOpening) Submit(ctx context.Context, id domain.SessionID, text, key string, caller domain.SessionID, metadata *domain.MessageMetadata) error {
	return a.m.SendSemanticWithOptions(ctx, id, text, key, ports.MessageDeliveryOptions{SenderSessionID: string(caller), MessageMetadata: metadata})
}

func TestWorkflowTrackedChatOpening(t *testing.T) {
	ctx := t.Context()
	var provider *archiveChatConversation
	m, st, chat, ids, _ := archiveChatFixture(t, func(i int, c *archiveChatConversation) ports.ChatConversation {
		if i == 2 {
			provider = c
		}
		return c
	})
	close(st.proceed)
	adapter := trackedOpening{m: m}
	svc := coordination.New(coordination.Deps{Store: st.Store, Spawner: adapter, Messenger: adapter, InputGate: m})
	input := coordination.Input{RequestID: "tracked-chat", CallerSessionID: ids[0], Operation: "spawn", NotificationPolicy: "on-completion", Spawn: &coordination.SpawnSpec{ProjectID: "mer", Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Prompt: "tracked brief"}}
	work, err := svc.Submit(ctx, input)
	require.NoError(t, err)
	require.Equal(t, "pending", work.Phase, work.ErrorMessage)
	id := work.TargetSessionID
	require.NotEmpty(t, id)
	owner, err := st.WorkflowOwner(ctx, id)
	require.NoError(t, err)
	require.Equal(t, "engine", owner.Executor)
	require.Equal(t, domain.ImplementationWorkflow, owner.WorkflowRef)
	replay, err := svc.Submit(ctx, input)
	require.NoError(t, err)
	require.Equal(t, id, replay.TargetSessionID)
	require.Equal(t, work.RequestHash, replay.RequestHash)
	correction, err := chat.Send(ctx, id, ports.ChatUserMessage{Text: "correction", Origin: domain.MessageOriginHuman, ClientMessageID: "correction"})
	require.NoError(t, err)
	require.Equal(t, domain.TurnStateQueued, correction.State)
	require.NoError(t, svc.AssignBound(ctx, work.ID, ids[0], id))
	work, err = svc.Get(ctx, work.ID)
	require.NoError(t, err)
	require.NotNil(t, work.AcceptedAt)
	turn, err := st.TurnByID(ctx, work.TargetTurnID)
	require.NoError(t, err)
	require.Equal(t, "provider-turn-1", turn.ProviderTurnID)
	provider.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted}
	awaitArchiveChat(t, func() bool {
		next, err := st.TurnByID(ctx, correction.ID)
		return err == nil && next.ProviderTurnID == "provider-turn-2"
	})
	messages, err := st.ConversationMessages(ctx, turn.ConversationID)
	require.NoError(t, err)
	require.Len(t, messages, 2)
	require.Equal(t, domain.CoordinationWorkDeliveryID(work.ID), messages[0].ClientMessageID)
	require.Equal(t, string(ids[0]), messages[0].SenderSessionID)
	require.Equal(t, domain.MessageOriginAutomation, messages[0].Origin)
	require.Equal(t, correction.ID, messages[1].TurnID)
	provider.mu.Lock()
	defer provider.mu.Unlock()
	require.Len(t, provider.sent, 2)
	require.Equal(t, "tracked brief", provider.sent[0].Text)
	require.Equal(t, "correction", provider.sent[1].Text)
}

type workflowChatProvider struct {
	*archiveChatConversation
	acknowledged chan string
}

func (p *workflowChatProvider) AcknowledgeProviderEvent(_ context.Context, id string) error {
	p.acknowledged <- id
	return nil
}

// The controller acknowledges a lifecycle event after its projection commits.
// Receiving from the provider stream alone does not establish that boundary.
func (p *workflowChatProvider) complete(t *testing.T, event ports.ChatEvent) {
	t.Helper()
	event.ProviderEventID = "completion-" + event.ProviderTurnID
	p.events <- event
	select {
	case id := <-p.acknowledged:
		require.Equal(t, event.ProviderEventID, id)
	case <-time.After(15 * time.Second):
		t.Fatalf("controller did not acknowledge %s", event.ProviderEventID)
	}
}

func TestWorkflowRootForkReviewConsent(t *testing.T) {
	ctx := t.Context()
	m, st, _, ids, _ := archiveChatFixture(t)
	close(st.proceed)
	deferredBackground(m)
	project, _, err := st.GetProject(ctx, "mer")
	require.NoError(t, err)
	project.RepoOriginURL = "https://github.com/org/repo.git"
	project.Config.AutoReview = true
	project.Config.Reviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerClaudeCode}}
	project.Config.AdditionalReviewers = []domain.ReviewerConfig{{Harness: domain.ReviewerCodex}, {Harness: domain.ReviewerDeepSeek}, {Harness: domain.ReviewerOpenCodeV2}}
	require.NoError(t, st.UpsertProject(ctx, project))
	st.SetWorkflowAgentResolver(func(_ context.Context, _ domain.ProjectID, r flow.Role) (flow.TaskAgentSettings, error) {
		return flow.TaskAgentSettings{Model: r.Model, Effort: r.Effort, AccountID: "fixture"}, nil
	})
	const custom = "team.implementation@1"
	const design = "team.design-first@2"
	publish := func(d flow.Definition) {
		_, err := st.EditWorkflow(ctx, domain.ProjectID(project.ID), "publish", "", d)
		require.NoError(t, err)
	}
	for _, d := range flow.ExampleDefinitions() {
		switch d.Ref {
		case "team.specification@1":
			publish(d)
		case "team.review-panel@1":
			roster := append(project.Config.Reviewers, project.Config.AdditionalReviewers...)
			docPanel, err := flow.Import(d.Source)
			require.NoError(t, err)
			templates := flow.TemplateCatalogue{}
			for _, v := range flow.IncludedTemplates() {
				templates[v.Ref] = v
			}
			for i, role := range []string{"general", "intent", "compliance", "security"} {
				copy, err := flow.Independent(d.Source, role, "", templates)
				require.NoError(t, err)
				a := copy.Definition
				a.Harness = string(roster[i].Harness)
				docPanel.Fields["agents"].(flow.Record)[role] = a
			}
			d.Source = docPanel.Canonical()
			publish(d)
			doc, err := flow.Import(flow.Implementation)
			require.NoError(t, err)
			replacement, err := flow.Import(flow.ReviewReplacement())
			require.NoError(t, err)
			doc.Fields["watch"].([]any)[0] = replacement.Fields
			doc.Fields["inputs"].(flow.Record)["plan"] = "Artifact"
			doc.Fields["id"] = custom
			publish(flow.Definition{Ref: custom, Source: doc.Canonical()})
		case "team.design-first@1":
			d.Source = strings.NewReplacer(d.Ref, design, domain.ImplementationWorkflow, custom).Replace(d.Source)
			d.Ref = design
			publish(d)
		}
	}
	for _, ref := range []string{domain.ImplementationWorkflow, design} {
		cfg := asyncChatSpawnConfig("")
		cfg.WorkflowRef = ref
		cfg.Fork = &ports.SpawnFork{SourceSessionID: ids[0], StartPoint: "abc", PrepareChat: func(context.Context, ports.ForkTarget) (string, error) { return "fork", nil }}
		rec, _, _, err := m.Spawn(ctx, cfg)
		require.NoError(t, err)
		saved, found, err := st.GetSession(ctx, rec.ID)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, ref, saved.WorkflowRef)
		require.Equal(t, ref == domain.ImplementationWorkflow, saved.AutoReviewEnabled)
		owner, err := st.WorkflowOwner(ctx, rec.ID)
		require.NoError(t, err)
		graph, err := st.WorkflowGraph(ctx, owner.Snapshot)
		require.NoError(t, err)
		plan, err := flow.Recompile(graph, owner.Snapshot)
		require.NoError(t, err)
		require.False(t, plan.Publisher().Approved())
	}
}

func TestWorkflowChatOpening(t *testing.T) {
	for _, followup := range []bool{true, false} {
		t.Run(map[bool]string{true: "follow-up during provisioning", false: "retry"}[followup], func(t *testing.T) {
			ctx := t.Context()
			var provider *workflowChatProvider
			m, st, chat, _, _ := archiveChatFixture(t, func(i int, c *archiveChatConversation) ports.ChatConversation {
				if i == 2 {
					provider = &workflowChatProvider{c, make(chan string, 1)}
					return provider
				}
				return c
			})
			close(st.proceed)
			deferred := deferredBackground(m)
			cfg := asyncChatSpawnConfig("opening brief")
			rec, _, _, err := m.Spawn(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if followup {
				if _, err := chat.Send(ctx, rec.ID, ports.ChatUserMessage{Origin: domain.MessageOriginHuman, Text: "correction", ClientMessageID: "follow-up"}); err != nil {
					t.Fatal(err)
				}
			}
			(*deferred)[0]()
			sent := func() []string {
				provider.mu.Lock()
				defer provider.mu.Unlock()
				var out []string
				for _, msg := range provider.sent {
					out = append(out, msg.Text)
				}
				return out
			}
			if len(sent()) != 0 {
				t.Fatal("provider started before workflow admission", sent())
			}
			owner, err := st.WorkflowOwner(ctx, rec.ID)
			if err != nil || !owner.Assign || owner.Executor != "engine" || owner.WorkflowRef != domain.ImplementationWorkflow {
				t.Fatal("missing opening", err)
			}
			if followup {
				// A new Chat service has not reconnected the saved controller yet.
				cold := chatsvc.New(chatsvc.Options{Store: st.Store, Sessions: st.Store})
				launcher := m.chat
				m.chat = integrationChatLauncher{cold}
				err = m.SendWorkflowBrief(ctx, rec.ID, owner.Brief, "effect-key")
				m.chat = launcher
				if !errors.Is(err, chatsvc.ErrNoController) || !errors.Is(err, ports.ErrWorkflowOpeningDeferred) {
					t.Fatalf("before controller recovery: %v", err)
				}
			}
			for range 2 {
				if err := m.SendWorkflowBrief(ctx, rec.ID, owner.Brief, "effect-key"); err != nil {
					t.Fatal(err)
				}
			}
			if got := sent(); len(got) != 1 || got[0] != "opening brief" {
				t.Fatal("first turn", got)
			}
			conv, err := st.ConversationForSession(ctx, rec.ID)
			if err != nil {
				t.Fatal(err)
			}
			msg, found, err := st.ConversationMessageByClientID(ctx, conv.ID, "effect-key")
			if err != nil || !found || msg.Origin != domain.MessageOriginHuman {
				t.Fatal("opening attribution", found, msg.Origin, err)
			}
			turn, err := st.TurnByID(ctx, msg.TurnID)
			if err != nil || turn.ProviderTurnID == "" {
				t.Fatal("unconfirmed turn", err)
			}
			event := ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: turn.ProviderTurnID, TurnState: domain.TurnStateCompleted}
			if !followup {
				event.TurnState = domain.TurnStateFailed
				event.Err = errors.New("You've hit your session limit")
				event.UsageLimitResetsAt = time.Now().Add(time.Hour)
			}
			provider.complete(t, event)
			settled, err := st.TurnByID(ctx, turn.ID)
			require.NoError(t, err)
			require.Equal(t, event.TurnState, settled.State)
			if followup {
				awaitArchiveChat(t, func() bool { return len(sent()) >= 2 })
				if err := chat.DrainQueued(ctx, rec.ID); err != nil {
					t.Fatal(err)
				}
				if got := sent(); len(got) != 2 || got[1] != "correction" {
					t.Fatal("provider turn order", got)
				}
				correction, ok, err := st.ConversationMessageByClientID(ctx, conv.ID, "follow-up")
				if err != nil || !ok {
					t.Fatal("missing correction", err)
				}
				next, err := st.TurnByID(ctx, correction.TurnID)
				if err != nil {
					t.Fatal(err)
				}
				require.Equal(t, "provider-turn-2", next.ProviderTurnID)
				event.ProviderTurnID = next.ProviderTurnID
				provider.complete(t, event)
				settled, err := st.TurnByID(ctx, next.ID)
				require.NoError(t, err)
				require.Equal(t, domain.TurnStateCompleted, settled.State)
				messages, err := st.ConversationMessages(ctx, conv.ID)
				if err != nil || len(messages) < 2 || messages[0].ID != msg.ID || messages[1].ID != correction.ID {
					t.Error("transcript order", msg.Sequence, correction.Sequence, err)
				}
				anchor, err := st.ConversationEditAnchor(ctx, conv.ID, next.ID)
				if err != nil || !anchor.HasPriorContext || anchor.ForkAfterSequence < msg.Sequence || anchor.PreviousProviderTurnID != turn.ProviderTurnID {
					t.Error("missing opening context", anchor, err)
				}
				saved, _, err := st.GetSession(ctx, rec.ID)
				if err != nil || saved.Metadata.LatestUserPrompt != "correction" {
					t.Error("latest prompt", saved.Metadata.LatestUserPrompt, err)
				}
				return
			}
			if err := chat.SetTurnAutoResume(ctx, rec.ID, turn.ID, true); err != nil {
				t.Fatal("usage limit retry", err)
			}
			if _, err := chat.RetryTurn(ctx, rec.ID, turn.ID); err != nil {
				t.Fatal("manual retry", err)
			}
			if got := sent(); len(got) != 2 || got[1] != "opening brief" {
				t.Fatal("retry", got)
			}
		})
	}
}

func TestImplementationEmptyChatOpening(t *testing.T) {
	ctx := t.Context()
	m, st, _, _, _ := archiveChatFixture(t)
	close(st.proceed)
	deferred := deferredBackground(m)
	rec, _, _, err := m.Spawn(ctx, asyncChatSpawnConfig(""))
	if err != nil {
		t.Fatal(err)
	}
	(*deferred)[0]()
	owner, err := st.WorkflowOwner(ctx, rec.ID)
	if err != nil || owner.Assign || owner.Brief != "" || owner.Executor != "engine" || owner.WorkflowRef != domain.ImplementationWorkflow {
		t.Fatal("unexpected assignment", owner, err)
	}
	if _, pending, err := st.WorkflowChatOpening(ctx, rec.ID); err != nil || pending {
		t.Fatal("unexpected reserved input", err)
	}
}

// Model the ACP driver's Auto-to-Default fallback when Auto disappears.
type launchPolicyDriver struct {
	integrationChatDriver
	checks      []bool
	unavailable bool
	provider    *integrationChatConversation
}

func (d *launchPolicyDriver) Start(_ context.Context, cfg ports.ChatStartConfig) (ports.ChatConversation, error) {
	d.checks = append(d.checks, cfg.CheckLaunchApproval)
	if d.unavailable && cfg.CheckLaunchApproval && cfg.Permissions == ports.PermissionModeAuto {
		return nil, ports.ErrChatPermissionModeUnsupported
	}
	return d.provider, nil
}

func TestAndroidLaunchRetry(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	st := sqlitetest.MustOpenAt(t, dir)
	require.NoError(t, st.UpsertProject(ctx, domain.ProjectRecord{
		ID: string(chatTestProject), Path: dir, Config: testRoleAgents(), RegisteredAt: time.Now(),
	}))
	driver := &launchPolicyDriver{integrationChatDriver: integrationChatDriver{harness: domain.HarnessClaudeCode},
		unavailable: true, provider: newIntegrationChatConversation("claude-thread")}
	var ids atomic.Int64
	restart := func() (*Manager, *[]func()) {
		service := chatsvc.New(chatsvc.Options{Store: st, Sessions: st,
			Drivers: integrationChatRegistry{domain.HarnessClaudeCode: driver}, Log: slog.New(slog.DiscardHandler),
			NewID: func() string { return fmt.Sprintf("retry-%d", ids.Add(1)) },
		})
		t.Cleanup(func() { service.StopAll(context.Background()) })
		m := New(Deps{
			Runtime: &fakeRuntime{}, Agents: fakeAgents{}, Workspace: &fakeWorkspace{path: t.TempDir()},
			Store: st, Messenger: &fakeMessenger{}, Chat: realQueueDrainLauncher{integrationChatLauncher{service: service}},
			Lifecycle: lifecycle.New(st, nil), DataDir: dir, LookPath: func(string) (string, error) { return "/bin/true", nil },
			Logger: slog.New(slog.DiscardHandler),
		})
		m.browserCapabilities = browsersvc.NewAuthority()
		return m, deferredBackground(m)
	}
	cfg := planningChatSpawnConfig("keep this brief")
	cfg.Harness, cfg.ExpectedApprovalMode = domain.HarnessClaudeCode, ports.PermissionModeAuto
	m, work := restart()
	rec, _, _, err := m.Spawn(ctx, cfg)
	require.NoError(t, err)
	(*work)[0]()
	for _, unavailable := range []bool{true, false} {
		stored, found, err := st.GetSession(ctx, rec.ID)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, domain.SessionProvisionFailed, stored.ProvisionState)
		driver.unavailable = unavailable
		m, work = restart()
		_, err = m.ResumeAgentWithMode(ctx, rec.ID)
		require.NoError(t, err)
		require.Len(t, *work, 1)
		(*work)[0]()
		pending, err := st.LaunchApprovalPending(ctx, rec.ID, cfg.Harness)
		require.NoError(t, err)
		require.Equal(t, unavailable, pending)
		if unavailable {
			require.Empty(t, driver.provider.sent)
			require.Equal(t, []bool{true, true}, driver.checks)
		}
	}
	require.Equal(t, []bool{true, true, true}, driver.checks)
	require.Len(t, driver.provider.sent, 1)
	require.Equal(t, "keep this brief", driver.provider.sent[0].Text)
	require.Equal(t, ports.PermissionModeAuto, driver.provider.sent[0].Settings.Approval)
}

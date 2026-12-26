package workflow

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type openingChat struct {
	Sessions
	ports.ChatConversation
	ports.ChatDriver
	ports.ChatDriverRegistry
	chat    *chatsvc.Service
	events  chan ports.ChatEvent
	sends   chan string
	sendErr error
}

func (p *openingChat) Driver(domain.AgentHarness) (ports.ChatDriver, error) { return p, nil }
func (*openingChat) SupportsChat(domain.AgentHarness) bool                  { return true }
func (*openingChat) Harness() domain.AgentHarness                           { return domain.HarnessCodex }
func (p *openingChat) Probe(context.Context) (ports.ChatCapabilities, error) {
	return p.Capabilities(), nil
}
func (p *openingChat) Start(context.Context, ports.ChatStartConfig) (ports.ChatConversation, error) {
	return p, nil
}
func (*openingChat) ProviderConversationID() string { return "chat" }
func (*openingChat) Capabilities() ports.ChatCapabilities {
	return ports.ChatCapabilities{ports.ChatCapabilityStreaming: true, ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true, ports.ChatCapabilityResume: true}
}
func (p *openingChat) Events() <-chan ports.ChatEvent { return p.events }
func (*openingChat) PreservesProviderOnClose() bool   { return true }
func (p *openingChat) Close() error                   { close(p.events); return nil }
func (p *openingChat) SendTurn(_ context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	p.sends <- msg.Text
	if p.sendErr != nil {
		return ports.ChatTurnRef{}, p.sendErr
	}
	return ports.ChatTurnRef{ProviderTurnID: msg.Text}, nil
}
func (p *openingChat) SendWorkflowBrief(ctx context.Context, id domain.SessionID, brief, key string) error {
	_, err := p.chat.RelaySessionChatTurn(ctx, id, brief, key, ports.MessageDeliveryOptions{WorkflowOpening: true})
	return err
}

func openingRoot(t *testing.T, tracked bool) (*harness, domain.SessionRecord) {
	t.Helper()
	return openingFixture(t, tracked, false)
}

func openingFixture(t *testing.T, tracked, gate bool) (*harness, domain.SessionRecord) {
	h := fixture(t, implementation, false)
	ref := implementation
	if gate {
		ref = "team.early-gate@1"
		src := strings.Replace(flow.Implementation, implementation, ref, 1)
		src = strings.Replace(src, "  - if: $ctx.assign", `  - id: check
    human: Start the task?
    with: {brief: $in.prompt}
    choices: [approve, reject]
  - if: {eq: [$check.choice, reject]}
    then:
      - end: rejected
  - if: $ctx.assign`, 1)
		_, err := h.Store.EditWorkflow(h.ctx, "project", "publish", "", flow.Definition{Ref: ref, Source: src})
		must(t, err)
	}
	l, err := h.Store.ResolveWorkflow(h.ctx, "project", flow.Selection{Ref: ref, Harness: "codex", Model: "test", Effort: "default", Permissions: "auto"})
	must(t, err)
	l.ReserveChatOpening = true
	client := "direct"
	if tracked {
		l.RequestID, l.Sender = "launch", h.id.Root
		client = domain.CoordinationWorkDeliveryID(l.RequestID)
		meta := domain.NewMessageMetadata(domain.MessageSourceQueue, client, domain.MessagePurpose{Intent: domain.MessageIntentTaskStartRequest}, domain.DaemonMessageIdentity())
		meta.RequestID = l.RequestID
		_, _, err = h.Store.ReserveCoordinationWork(h.ctx, domain.CoordinationWork{ID: l.RequestID, CallerSessionID: l.Sender, Operation: "spawn", RequestHash: "hash", PayloadJSON: `{"workflowAssignment":true,"message":"brief","spawn":{"workflowRef":"ao.implementation@1","prompt":"brief"}}`, WakeState: "unavailable", MessageMetadata: meta, CreatedAt: h.now})
		must(t, err)
	}
	rec, _, err := h.Store.CreateClientRequestSession(h.ctx, domain.SessionRecord{ClientRequestID: client, ClientRequestHash: "hash", ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now, WorkflowRef: ref, WorkflowLaunch: l})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "brief", true))
	if tracked {
		_, err = h.Store.SetCoordinationTarget(h.ctx, l.RequestID, rec.ID, rec.Mode, h.now)
		must(t, err)
	}
	_, err = h.Store.CreateConversation(h.ctx, "chat", domain.ConversationScopeSession, rec.ProjectID, rec.ID, h.now)
	must(t, err)
	plan, err := flow.PinnedImplementation(l.Graph, l.Snapshot, ref, false, false)
	must(t, err)
	must(t, h.Start(h.ctx, Launch{Run: h.id, Live: true, Epoch: 1, Policy: 1, Plan: plan, Inputs: flow.Record{"prompt": "brief", "files": []any{}}, Context: flow.Record{"assign": true}}))
	return h, rec
}

type chatDelivery struct {
	*queueLead
	chat *chatsvc.Service
}

func (d chatDelivery) Submit(ctx context.Context, id domain.SessionID, brief, key string, caller domain.SessionID, meta *domain.MessageMetadata) error {
	_, err := d.chat.RelaySessionChatTurn(ctx, id, brief, key, ports.MessageDeliveryOptions{SenderSessionID: string(caller), MessageMetadata: meta})
	return err
}

func openingService(t *testing.T, h *harness) *openingChat {
	t.Helper()
	return openingServiceWithStore(t, h, h.Store)
}

func openingServiceWithStore(t *testing.T, h *harness, db chatsvc.Store) *openingChat {
	t.Helper()
	p := &openingChat{events: make(chan ports.ChatEvent, 1), sends: make(chan string, 4)}
	p.chat = chatsvc.New(chatsvc.Options{Store: db, Sessions: h.Store, Drivers: p, NewID: uuid.NewString})
	t.Cleanup(func() { p.chat.StopAll(context.Background()) })
	return p
}

func openingController(t *testing.T, h *harness, rec domain.SessionRecord) (*Host, *openingChat) {
	t.Helper()
	p := openingService(t, h)
	_, err := p.chat.Start(h.ctx, chatsvc.StartConfig{SessionID: rec.ID, ProjectID: rec.ProjectID, Kind: rec.Kind, Harness: rec.Harness, WorkspacePath: h.dir})
	must(t, err)
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	host.Sessions = p
	host.DrainChatQueue = p.chat.DrainQueued
	d := chatDelivery{&queueLead{Store: h.Store, target: rec.ID}, p.chat}
	host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store, Messenger: d, InputGate: d, Now: func() time.Time { return h.now }})
	return host, p
}

// The interruption must survive a restart regardless of which side of
// provider admission the controller reached.
func checkTrackedInterruption(t *testing.T, h *harness, rec domain.SessionRecord, stop domain.TaskCommand) {
	t.Helper()
	runLiveTaskCommand(t, h, stop, "")
	if stop == domain.TaskHold {
		runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
	} else {
		runLiveTaskCommand(t, h, domain.TaskRestore, "")
	}
	w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
	must(t, err)
	require.Equal(t, "interrupted", w.Outcome)
	require.NotNil(t, w.DispatchStartedAt)
	require.Nil(t, w.AcceptedAt)
	lead := &queueLead{Store: h.Store, target: rec.ID}
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	host.Merge.Runtime.Coordination = coordination.New(coordination.Deps{Store: h.Store, Messenger: lead, InputGate: lead, Now: func() time.Time { return h.now }})
	scan := func() {
		o, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
		must(t, err)
		must(t, host.advance(h.ctx, o))
	}
	scan()
	require.Len(t, h.view().Commands, 1)
	h.now = h.now.Add(lease + time.Second)
	for range 3 {
		scan()
	}
	require.Zero(t, len(h.view().Commands))
	require.Zero(t, lead.sends)
	w, _, err = h.Store.GetCoordinationWork(h.ctx, w.ID)
	must(t, err)
	require.Equal(t, "interrupted", w.Outcome)
	require.Nil(t, w.AcceptedAt)
}

func TestLiveImplementationChatClaimBeforeWrite(t *testing.T) {
	for _, stop := range []domain.TaskCommand{domain.TaskHold, domain.TaskStopAndArchive} {
		t.Run("tracked/"+string(stop), func(t *testing.T) {
			h, rec := openingRoot(t, true)
			claim := h.claim("task.lead")
			ok, err := h.Store.BeginCoordinationDispatch(h.ctx, "launch", rec.Mode, "", h.now)
			must(t, err)
			require.True(t, ok)
			h.restart()
			checkTrackedInterruption(t, h, rec, stop)
			reserved, err := h.Store.WorkflowOpeningUnadmitted(h.ctx, rec.ID, claim.Epoch)
			must(t, err)
			require.False(t, reserved)
			o, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
			must(t, err)
			require.NotEmpty(t, o.RunID)
			if stop == domain.TaskStopAndArchive {
				require.NotEqual(t, claim.ID, o.RunID)
			}
			runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
		})
	}
	for _, tracked := range []bool{false, true} {
		t.Run(map[bool]string{true: "tracked", false: "direct"}[tracked], func(t *testing.T) {
			h, rec := openingRoot(t, tracked)
			conv, err := h.Store.ConversationForSession(h.ctx, rec.ID)
			must(t, err)
			_, err = h.Store.AppendUserMessage(h.ctx, conv.ID, rec.ID, "setup", domain.ConversationMessage{ID: "correction", Text: "correction", Origin: domain.MessageOriginHuman}, "second", h.now.Add(time.Second))
			must(t, err)
			h.claim("task.lead")
			if tracked {
				ok, err := h.Store.BeginCoordinationDispatch(h.ctx, "launch", rec.Mode, "", h.now)
				must(t, err)
				require.True(t, ok)
			}
			h.restart()
			host, p := openingController(t, h, rec)
			advanceLive(h, host)
			require.Empty(t, p.sends)
			h.now = h.now.Add(lease + time.Second)
			advanceLive(h, host)
			require.Empty(t, p.sends)
			if tracked {
				w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
				must(t, err)
				require.Equal(t, "pending", w.Phase)
				require.Nil(t, w.DispatchStartedAt)
			}
			for range 2 {
				advanceLive(h, host)
			}
			require.Zero(t, len(h.view().Commands))
			require.Len(t, p.sends, 1)
			require.Equal(t, "brief", <-p.sends)
			p.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "brief", TurnState: domain.TurnStateCompleted}

			require.Eventually(t, func() bool { return len(p.sends) > 0 }, 3*time.Second, time.Millisecond)
			require.Equal(t, "correction", <-p.sends)
			advanceLive(h, host)
			require.Empty(t, p.sends)
			if tracked {
				w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
				must(t, err)
				require.NotNil(t, w.AcceptedAt)
			}
		})
	}
}

func TestLiveImplementationInterruptedChatWithoutReservation(t *testing.T) {
	for _, stop := range []domain.TaskCommand{domain.TaskHold, domain.TaskStopAndArchive} {
		t.Run("receipted/"+string(stop), func(t *testing.T) {
			h, rec := openingRoot(t, true)
			h.claim("task.lead")
			ok, err := h.Store.BeginCoordinationDispatch(h.ctx, "launch", rec.Mode, "", h.now)
			must(t, err)
			require.True(t, ok)
			w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
			must(t, err)
			_, p := openingController(t, h, rec)
			// Stop after Chat commits provider acceptance, before coordination
			// can bind the turn to the tracked request.
			turn, err := p.chat.RelaySessionChatTurn(h.ctx, rec.ID, "brief", domain.CoordinationWorkDeliveryID(w.ID), ports.MessageDeliveryOptions{
				SenderSessionID: string(w.CallerSessionID), MessageMetadata: w.MessageMetadata,
			})
			must(t, err)
			require.Len(t, p.sends, 1)
			require.Equal(t, "brief", <-p.sends)
			p.chat.StopAll(h.ctx)
			h.restart()
			must(t, h.Store.SettleTurnByID(h.ctx, turn, domain.TurnStateInterrupted, "Task stopped", h.now))
			checkTrackedInterruption(t, h, rec, stop)
			runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
		})
	}
	h, rec := openingRoot(t, true)
	h.claim("task.lead")
	ok, err := h.Store.BeginCoordinationDispatch(h.ctx, "launch", rec.Mode, "", h.now)
	must(t, err)
	require.True(t, ok)
	w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
	must(t, err)
	// The keyed insert took the opening but the coordination acknowledgement
	// never committed. An interruption alone cannot prove non-delivery.
	created, err := h.Store.AppendUserMessage(h.ctx, "chat", rec.ID, "setup", domain.ConversationMessage{
		ID: "brief", Text: "brief", Origin: domain.MessageOriginAutomation, WorkflowOpening: true,
		ClientMessageID: domain.CoordinationWorkDeliveryID(w.ID), SenderSessionID: string(w.CallerSessionID),
	}, "first", h.now)
	must(t, err)
	require.True(t, created)
	must(t, h.Store.CancelAllQueuedTurns(h.ctx, "chat", h.now))
	// A different input from the same sender and target is not the opening.
	created, err = h.Store.AppendUserMessage(h.ctx, "chat", rec.ID, "setup", domain.ConversationMessage{
		ID: "other", Text: "other", Origin: domain.MessageOriginAutomation,
		ClientMessageID: domain.CoordinationWorkDeliveryID("other"), SenderSessionID: string(w.CallerSessionID),
	}, "second", h.now)
	must(t, err)
	require.True(t, created)
	must(t, h.Store.BindTurnToProvider(h.ctx, "second", "provider-other", h.now))
	must(t, h.Store.RecordConversationInputReceipt(h.ctx, "second", "provider-other", h.now))
	must(t, h.Store.SettleTurnByID(h.ctx, "second", domain.TurnStateCompleted, "", h.now))
	runLiveTaskCommand(t, h, domain.TaskHold, "")
	runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
	h.now = h.now.Add(lease + time.Second)
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	advanceLive(h, host)
	commands := h.view().Commands
	require.Len(t, commands, 1)
	require.Equal(t, "inspection", commands[0].Status)
	require.ErrorIs(t, h.Store.CheckWorkflowClosure(h.ctx, rec.ID, "accepted"), domain.ErrTaskUnsettled)
}

func TestLiveImplementationChatClaimRestored(t *testing.T) {
	h, rec := openingRoot(t, false)
	h.claim("task.lead")
	h.restart()
	runLiveTaskCommand(t, h, domain.TaskStopAndArchive, "")
	runLiveTaskCommand(t, h, domain.TaskRestore, "")
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	lead := &leadReceiver{onInput: func() {}}
	host.Sessions = lead
	h.now = h.now.Add(lease + time.Second)
	for range 3 {
		o, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
		must(t, err)
		must(t, host.advance(h.ctx, o))
	}
	require.Zero(t, len(h.view().Commands))
	o, err := h.Store.WorkflowOwner(h.ctx, rec.ID)
	must(t, err)
	require.NotEmpty(t, o.RunID)
	require.NotEqual(t, h.id.ID, o.RunID)
	require.Zero(t, lead.calls)
	runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
}

func TestLiveImplementationChatWithdrawal(t *testing.T) {
	for _, scenario := range []string{"idle", "held", "restart", "interrupted", "interrupted-restart"} {
		t.Run(scenario, func(t *testing.T) {
			h, rec := openingRoot(t, true)
			interrupted := scenario == "interrupted" || scenario == "interrupted-restart"
			if interrupted {
				h.claim("task.lead")
				ok, err := h.Store.BeginCoordinationDispatch(h.ctx, "launch", rec.Mode, "", h.now)
				must(t, err)
				require.True(t, ok)
				h.restart()
				runLiveTaskCommand(t, h, domain.TaskHold, "")
				runLiveTaskCommand(t, h, domain.TaskReleaseHold, "")
				resumeOpening(t, h)
			}
			host, p := openingController(t, h, rec)
			turn, err := p.chat.Send(h.ctx, rec.ID, ports.ChatUserMessage{Text: "correction", Origin: domain.MessageOriginHuman, ClientMessageID: "second"})
			must(t, err)
			require.Equal(t, domain.TurnStateQueued, turn.State)
			w, _, err := h.Store.GetCoordinationWork(h.ctx, "launch")
			must(t, err)
			if interrupted {
				require.Equal(t, "interrupted", w.Outcome)
				require.NotNil(t, w.DispatchStartedAt)
				advanceLive(h, host)
				pending, err := h.Store.WorkflowChatDrainPending(h.ctx, rec.ID)
				must(t, err)
				require.False(t, pending)
				require.Empty(t, p.sends)
				h.now = h.now.Add(lease + time.Second)
				advanceLive(h, host)
				require.Zero(t, len(h.view().Commands))
			} else {
				_, err = h.Store.MutateSessionRecord(h.ctx, w.CallerSessionID, func(r *domain.SessionRecord) (bool, error) {
					r.Activity.State = domain.ActivityExited
					return true, nil
				})
				must(t, err)
				// Coordination uses the fixture clock, behind the controller's
				// wall clock. Queue recovery must follow committed state.
				advanceLive(h, host)
				w, _, err = h.Store.GetCoordinationWork(h.ctx, "launch")
				must(t, err)
				require.Equal(t, "cancelled", w.Outcome)
			}
			require.Empty(t, p.sends)
			switch scenario {
			case "held":
				task, _, err := h.Store.GetTaskWorkflow(h.ctx, rec.ID)
				must(t, err)
				_, _, err = h.Store.BeginTaskOperation(h.ctx, rec.ID, "hold", domain.TaskHold, "", task.Revision, h.now)
				must(t, err)
				advanceLive(h, host)
				require.Empty(t, p.sends)
				return
			case "restart", "interrupted-restart":
				p.chat.StopAll(context.Background())
				h.restart()
				host, p = openingController(t, h, rec)
				pending, err := h.Store.WorkflowChatDrainPending(h.ctx, rec.ID)
				must(t, err)
				require.True(t, pending)
			}
			for range 2 {
				advanceLive(h, host)
			}
			require.Len(t, p.sends, 1)
			require.Equal(t, "correction", <-p.sends)
			p.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "correction", TurnState: domain.TurnStateCompleted}
			require.Eventually(t, func() bool {
				r, err := h.Store.TurnByID(h.ctx, turn.ID)
				return err == nil && r.State == domain.TurnStateCompleted
			}, 3*time.Second, time.Millisecond)
			advanceLive(h, host)
			require.Empty(t, p.sends)
			runLiveTaskCommand(t, h, domain.TaskComplete, "accepted")
		})
	}
}

package workflow

import (
	"context"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type openingChat struct {
	Sessions
	ports.ChatConversation
	ports.ChatDriver
	ports.ChatDriverRegistry
	chat   *chatsvc.Service
	events chan ports.ChatEvent
	sends  chan string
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
func (p *openingChat) Close() error                   { close(p.events); return nil }
func (p *openingChat) SendTurn(_ context.Context, msg ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	p.sends <- msg.Text
	return ports.ChatTurnRef{ProviderTurnID: msg.Text}, nil
}
func (p *openingChat) SendWorkflowBrief(ctx context.Context, id domain.SessionID, brief, key string) error {
	_, err := p.chat.RelaySessionChatTurn(ctx, id, brief, key, ports.MessageDeliveryOptions{WorkflowOpening: true})
	return err
}

func TestLiveImplementationChatClaimBeforeWrite(t *testing.T) {
	h := fixture(t, implementation, false)
	l, err := flow.ResolveImplementation(implementation, "codex", "test", "default", "auto", false, false)
	must(t, err)
	l.ReserveChatOpening = true
	rec, err := h.Store.CreateSession(h.ctx, domain.SessionRecord{ProjectID: "project", Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle, LastActivityAt: h.now}, CreatedAt: h.now, UpdatedAt: h.now, WorkflowRef: implementation, WorkflowLaunch: l})
	must(t, err)
	h.id.Root = rec.ID
	must(t, h.Store.ProvisionWorkflow(h.ctx, rec.ID, "brief", true))
	conv, err := h.Store.CreateConversation(h.ctx, "chat", domain.ConversationScopeSession, rec.ProjectID, rec.ID, h.now)
	must(t, err)
	_, err = h.Store.AppendUserMessage(h.ctx, conv.ID, rec.ID, "setup", domain.ConversationMessage{ID: "correction", Text: "correction", Origin: domain.MessageOriginHuman}, "second", h.now.Add(time.Second))
	must(t, err)
	plan, err := flow.PinnedImplementation(l.Graph, l.Snapshot, implementation, false, false)
	must(t, err)
	must(t, h.Start(h.ctx, Launch{Run: h.id, Live: true, Epoch: 1, Policy: 1, Plan: plan, Inputs: flow.Record{"prompt": "brief", "files": []any{}}, Context: flow.Record{"assign": true}}))
	h.claim("task.lead")
	h.restart()
	p := &openingChat{events: make(chan ports.ChatEvent, 1), sends: make(chan string, 4)}
	p.chat = chatsvc.New(chatsvc.Options{Store: h.Store, Sessions: h.Store, Drivers: p, NewID: uuid.NewString})
	defer p.chat.StopAll(context.Background())
	_, err = p.chat.Start(h.ctx, chatsvc.StartConfig{SessionID: rec.ID, ProjectID: rec.ProjectID, Kind: rec.Kind, Harness: rec.Harness, WorkspacePath: h.dir})
	must(t, err)
	host := liveHost(h, &observedSessions{current: domain.Session{SessionRecord: rec}}, &reactionSink{}, &nativeLauncher{})
	host.Sessions = p
	advanceLive(h, host)
	require.Empty(t, p.sends)
	h.now = h.now.Add(lease + time.Second)
	for range 3 {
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
}

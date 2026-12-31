package deepseekharnessacp

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

type settledTransferSource struct {
	id     string
	events chan ports.ChatEvent
	once   sync.Once
}

func (s *settledTransferSource) ProviderConversationID() string { return s.id }
func (s *settledTransferSource) Capabilities() ports.ChatCapabilities {
	return ports.ChatCapabilities{ports.ChatCapabilityStreaming: true, ports.ChatCapabilityApprovals: true, ports.ChatCapabilityInterrupt: true, ports.ChatCapabilityResume: true}
}
func (s *settledTransferSource) SendTurn(context.Context, ports.ChatUserMessage) (ports.ChatTurnRef, error) {
	return ports.ChatTurnRef{}, errors.New("historical source must not receive a new turn")
}
func (s *settledTransferSource) Interrupt(context.Context, string) error { return nil }
func (s *settledTransferSource) ResolveRequest(context.Context, string, ports.ChatDecision) error {
	return nil
}
func (s *settledTransferSource) Events() <-chan ports.ChatEvent { return s.events }
func (s *settledTransferSource) Close() error                   { s.once.Do(func() { close(s.events) }); return nil }

type nativeTransferSourceDriver struct {
	source    *settledTransferSource
	failStart *atomic.Bool
}

func (d nativeTransferSourceDriver) Harness() domain.AgentHarness { return domain.HarnessClaudeCode }
func (d nativeTransferSourceDriver) Probe(context.Context) (ports.ChatCapabilities, error) {
	return d.source.Capabilities(), nil
}
func (d nativeTransferSourceDriver) Start(context.Context, ports.ChatStartConfig) (ports.ChatConversation, error) {
	if d.failStart != nil && d.failStart.Load() {
		return nil, errors.New("fixture target startup failure")
	}
	return &settledTransferSource{id: d.source.id, events: make(chan ports.ChatEvent)}, nil
}
func (d nativeTransferSourceDriver) Resume(context.Context, ports.ChatResumeConfig) (ports.ChatConversation, error) {
	return &settledTransferSource{id: d.source.id, events: make(chan ports.ChatEvent)}, nil
}
func (d nativeTransferSourceDriver) ExportConversation(ctx context.Context, cfg ports.ChatResumeConfig) (ports.ConversationExport, error) {
	return claudecode.New().ExportConversation(ctx, ports.ConversationExportRequest{NativeSessionRef: ports.NativeSessionRef{NativeSessionID: cfg.ProviderConversationID, ConfigDir: cfg.Env["CLAUDE_CONFIG_DIR"]}, Workspace: cfg.WorkspacePath})
}

type nativeTransferRegistry struct{ source, target ports.ChatDriver }

func (r nativeTransferRegistry) Driver(h domain.AgentHarness) (ports.ChatDriver, error) {
	if h == domain.HarnessClaudeCode {
		return r.source, nil
	}
	if h == domain.HarnessDeepSeek {
		return r.target, nil
	}
	return nil, ports.ErrChatUnsupported
}
func (r nativeTransferRegistry) SupportsChat(h domain.AgentHarness) bool {
	return h == domain.HarnessClaudeCode || h == domain.HarnessDeepSeek
}

func transferThroughService(ctx context.Context, t *testing.T, target ports.ChatDriver, exported ports.ConversationExport, root string, env map[string]string, model, followup string, expectRefusal bool) string {
	t.Helper()
	st := sqlitetest.MustOpenAt(t, t.TempDir())
	if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: root, RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	id := domain.SessionID("transfer-test")
	recordCreated, err := st.CreateSession(ctx, domain.SessionRecord{ID: id, ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	id = recordCreated.ID
	source := &settledTransferSource{id: exported.NativeID, events: make(chan ports.ChatEvent)}
	reader := chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
		row, err := st.LoadConversationSnapshot(ctx, id)
		return chatsvc.ConversationRows{Conversation: row.Conversation, ActiveBranch: row.ActiveBranch, Turns: row.Turns, Messages: row.Messages, Activities: row.Activities}, err
	})
	var failSourceStart atomic.Bool
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: reader, Drivers: nativeTransferRegistry{nativeTransferSourceDriver{source: source, failStart: &failSourceStart}, target}, NewID: uuid.NewString, Now: time.Now, Log: slog.New(slog.DiscardHandler)})
	ctrl, err := svc.Start(ctx, chatsvc.StartConfig{SessionID: id, ProjectID: "p", Harness: domain.HarnessClaudeCode, WorkspacePath: root, DataDir: root, Env: env, Model: "claude-original", SystemPrompt: "CURRENT_DSH_INSTRUCTIONS remain authoritative."})
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := st.GetSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Metadata.ProviderConversationID = exported.NativeID
	record.Metadata.ControllerGeneration = ctrl.Generation()
	if err = st.UpdateSession(ctx, record); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = svc.Stop(context.Background(), id)
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = persistenthost.Shutdown(stop, root, string(id))
	}()
	// A real transfer normally follows completed AO turns. Seed the durable
	// source projection as well as the native transcript to exercise that path.
	sourceConversation, err := st.ConversationForSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.AppendUserMessage(ctx, sourceConversation.ID, id, ctrl.Generation(), domain.ConversationMessage{ID: "source-user", Role: domain.MessageRoleUser, Origin: domain.MessageOriginHuman, Text: exported.Messages[0].Blocks[0].Text}, "source-turn", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = st.BindTurnToProvider(ctx, "source-turn", "source-native-turn", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = st.SettleAssistantMessage(ctx, sourceConversation.ID, "source-assistant", "source-native-turn", "final historical response", "source-assistant", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = st.SettleTurnByID(ctx, "source-turn", domain.TurnStateCompleted, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	request := domain.ProviderSwitchRequest{TargetHarness: domain.HarnessDeepSeek, TransferMode: "full", Model: model, IdempotencyKey: "first-followup"}
	message := ports.ChatUserMessage{Text: followup, Origin: domain.MessageOriginHuman, ClientMessageID: "first-followup"}
	turn, switched, err := svc.SwitchProviderAndSend(ctx, id, request, message)
	if expectRefusal {
		if err == nil || switched {
			t.Fatalf("expected capacity refusal, switched=%v err=%v", switched, err)
		}
		record, _, readErr := st.GetSession(ctx, id)
		if readErr != nil || record.Harness != domain.HarnessClaudeCode {
			t.Fatal("capacity failure changed owner", readErr)
		}
		if _, controllerErr := svc.Controller(id); controllerErr != nil {
			t.Fatal("source not restored", controllerErr)
		}
		t.Log("native capacity preflight refused before inference and restored Claude")
		return ""
	}
	if err != nil || !switched {
		t.Fatalf("actual switch-and-send: switched=%v err=%v", switched, err)
	}
	conversation, err := st.ConversationForSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-ticker.C:
		}
		snapshot, err := st.LoadConversationSnapshot(ctx, conversation.ID)
		if err != nil {
			t.Fatal(err)
		}
		complete := false
		for _, item := range snapshot.Turns {
			if item.ID == turn.ID && item.State == domain.TurnStateCompleted {
				complete = true
			}
		}
		if !complete {
			continue
		}
		if snapshot.ActiveBranch.Strategy != domain.ConversationBranchStrategyFullTransfer || snapshot.ActiveBranch.TransferManifest == "" {
			t.Fatal("strict transfer manifest missing")
		}
		if len(snapshot.Turns) != 2 || len(snapshot.Messages) != 4 {
			t.Fatalf("old Chat history duplicated: turns=%d messages=%d", len(snapshot.Turns), len(snapshot.Messages))
		}
		answer := ""
		for _, m := range snapshot.Messages {
			if m.Role == domain.MessageRoleAssistant && m.TurnID == turn.ID {
				answer = m.Text
			}
		}
		if _, _, err = svc.SwitchProviderAndSend(ctx, id, request, message); err != nil {
			t.Fatalf("duplicate send retry: %v", err)
		}
		failSourceStart.Store(true)
		recoveryErr := svc.SwitchProvider(ctx, id, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessClaudeCode, IdempotencyKey: "failed-switch-away"})
		failSourceStart.Store(false)
		if recoveryErr == nil {
			t.Fatal("fixture target startup failure accepted")
		}
		active, err := svc.Controller(id)
		if err != nil {
			t.Fatal(err)
		}
		selected := active.Settings()
		changed := selected
		changed.Model = `["fixture-local","different-model"]`
		if _, err = svc.SetTurnSettings(ctx, id, changed); !errors.Is(err, chatsvc.ErrFullTransferModelFixed) {
			t.Fatal("model selection did not refuse before save", err)
		}
		if _, err = svc.SetConfigOption(ctx, id, "model", ports.ChatConfigOptionValue{Select: changed.Model}); !errors.Is(err, chatsvc.ErrFullTransferModelFixed) {
			t.Fatal("native model option did not refuse before apply", err)
		}
		if err = svc.Stop(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err = persistenthost.Shutdown(ctx, root, string(id)); err != nil {
			t.Fatal(err)
		}
		owner, _, err := st.GetSession(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		cold, err := svc.Start(ctx, chatsvc.StartConfig{SessionID: id, ProjectID: "p", Harness: domain.HarnessDeepSeek, ProviderConversationID: owner.Metadata.ProviderConversationID, WorkspacePath: root, DataDir: root, Env: env, SystemPrompt: "CURRENT_DSH_INSTRUCTIONS remain authoritative."})
		if err != nil {
			t.Fatal("cold native resume after refused model selection", err)
		}
		if cold.Settings().Model != selected.Model {
			t.Fatal("cold resume changed the verified route")
		}
		second, err := svc.Send(ctx, id, ports.ChatUserMessage{Text: "SECOND_FOLLOWUP_ONCE: acknowledge without tools", Origin: domain.MessageOriginHuman, ClientMessageID: "second-followup"})
		if err != nil {
			t.Fatal("send after cold resume", err)
		}
		for finished := false; !finished; {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ticker.C:
			}
			rows, readErr := st.LoadConversationSnapshot(ctx, conversation.ID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			for _, saved := range rows.Turns {
				if saved.ID == second.ID && saved.State == domain.TurnStateCompleted {
					finished = true
				}
			}
			if finished && (len(rows.Turns) != 3 || len(rows.Messages) != 6) {
				t.Fatalf("cold resume duplicated history: turns=%d messages=%d", len(rows.Turns), len(rows.Messages))
			}
		}
		if err = svc.SwitchProvider(ctx, id, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessClaudeCode, IdempotencyKey: "switch-away"}); err != nil {
			t.Fatal("cannot switch away after cold resume", err)
		}
		t.Log("failed switch restored strict DSH policy; incompatible model refused before settings/provider mutation; cold resume and switch away succeeded")
		t.Log("real switch transaction committed one DSH branch and one new Chat turn, then one post-resume turn; duplicate send reused its receipt")
		return answer
	}
}

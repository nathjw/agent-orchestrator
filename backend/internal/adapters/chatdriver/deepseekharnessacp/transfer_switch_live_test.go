package deepseekharnessacp

import (
	"context"
	"errors"
	"log/slog"
	"sync"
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

type nativeTransferSourceDriver struct{ source *settledTransferSource }

func (d nativeTransferSourceDriver) Harness() domain.AgentHarness { return domain.HarnessClaudeCode }
func (d nativeTransferSourceDriver) Probe(context.Context) (ports.ChatCapabilities, error) {
	return d.source.Capabilities(), nil
}
func (d nativeTransferSourceDriver) Start(context.Context, ports.ChatStartConfig) (ports.ChatConversation, error) {
	return d.source, nil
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
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: reader, Drivers: nativeTransferRegistry{nativeTransferSourceDriver{source}, target}, NewID: uuid.NewString, Now: time.Now, Log: slog.New(slog.DiscardHandler)})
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
		if len(snapshot.Turns) != 1 || len(snapshot.Messages) != 2 {
			t.Fatalf("old Chat history duplicated: turns=%d messages=%d", len(snapshot.Turns), len(snapshot.Messages))
		}
		answer := ""
		for _, m := range snapshot.Messages {
			if m.Role == domain.MessageRoleAssistant {
				answer = m.Text
			}
		}
		if _, _, err = svc.SwitchProviderAndSend(ctx, id, request, message); err != nil {
			t.Fatalf("duplicate send retry: %v", err)
		}
		t.Log("real switch transaction committed one DSH branch and one new Chat turn; duplicate send reused its receipt")
		return answer
	}
}

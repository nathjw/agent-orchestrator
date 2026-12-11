package deepseekharnessacp

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/claudeacp"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

// Real Claude and DeepSeek turns through AO's Chat service and native adapters.
// Callers supply isolated CLAUDE_CONFIG_DIR (login only), plus the configured
// DeepSeek gateway and credential. All AO/DSH state and files are disposable.
func TestLiveClaudeToDeepSeekTransfer(t *testing.T) {
	if os.Getenv("AO_LIVE_CLAUDE_TRANSFER") != "1" {
		t.Skip("set AO_LIVE_CLAUDE_TRANSFER=1 with isolated Claude auth and DeepSeek route")
	}
	account := os.Getenv("CLAUDE_CONFIG_DIR")
	gateway := os.Getenv("AO_TRANSFER_LIVE_URL")
	if !filepath.IsAbs(account) || gateway == "" || os.Getenv("LITELLM_API_KEY") == "" {
		t.Fatal("isolated absolute CLAUDE_CONFIG_DIR, AO_TRANSFER_LIVE_URL and LITELLM_API_KEY required")
	}
	root := t.TempDir()
	home := filepath.Join(root, "dsh")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	patch, _ := json.Marshal([]map[string]any{
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"transfer-live": map[string]any{"api": "openai-completions", "apiKeyEnv": "LITELLM_API_KEY", "baseURL": gateway, "defaultMaxTokens": 2048, "models": []map[string]any{{"id": "deepseek-v4.1-flash", "contextWindow": 1047552, "maxTokens": 2048}}}}}},
		{"id": "acp", "config": map[string]any{"provider": "transfer-live", "model": "deepseek-v4.1-flash"}},
	})
	if err := os.WriteFile(filepath.Join(home, "cordis.patch.yml"), patch, 0o600); err != nil {
		t.Fatal(err)
	}
	const userFact = "CEDAR-7319"
	const toolFact = "QUARTZ-6284"
	if err := os.WriteFile(filepath.Join(root, "transfer-fixture.txt"), []byte("The tool marker is "+toolFact+".\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	st := sqlitetest.MustOpenAt(t, t.TempDir())
	if err := st.UpsertProject(ctx, domain.ProjectRecord{ID: "p", Path: root, RegisteredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	record, err := st.CreateSession(ctx, domain.SessionRecord{ID: "live-transfer", ProjectID: "p", Kind: domain.KindWorker, Harness: domain.HarnessClaudeCode, Mode: domain.SessionModeChat, CreatedAt: time.Now(), UpdatedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	id := record.ID
	reader := chatsvc.SnapshotReaderFunc(func(ctx context.Context, id string) (chatsvc.ConversationRows, error) {
		row, err := st.LoadConversationSnapshot(ctx, id)
		return chatsvc.ConversationRows{Conversation: row.Conversation, ActiveBranch: row.ActiveBranch, Turns: row.Turns, Messages: row.Messages, Activities: row.Activities}, err
	})
	log := slog.New(slog.DiscardHandler)
	sourceDriver := claudeacp.New(claudecode.New(), log, nil)
	svc := chatsvc.New(chatsvc.Options{Store: st, Sessions: st, Reader: reader, Drivers: nativeTransferRegistry{sourceDriver, New(deepseekharness.New(), log)}, NewID: uuid.NewString, Now: time.Now, Log: log})
	env := map[string]string{"CLAUDE_CONFIG_DIR": account, "DSH_HOME": home, "DSH_TELEMETRY_DISABLED": "1", "AO_RUN_FILE": filepath.Join(root, "no-daemon")}
	defer func() {
		stop, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		_ = svc.Stop(stop, id)
		_ = persistenthost.Shutdown(stop, root, string(id))
	}()
	cfg := chatsvc.StartConfig{SessionID: id, ProjectID: "p", Harness: domain.HarnessClaudeCode, WorkspacePath: root, DataDir: root, Env: env, SystemPrompt: "This is a disposable transfer test. Keep answers short. Only read transfer-fixture.txt when asked. Do not run other tools."}
	ctrl, err := svc.Start(ctx, cfg)
	if err != nil {
		t.Fatal("start real Claude in AO:", err)
	}
	// The daemon lifecycle normally saves these facts after controller startup.
	// This isolated service fixture has no daemon/lifecycle owner.
	record, _, err = st.GetSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	record.Metadata.ProviderConversationID = ctrl.ProviderConversationID()
	record.Metadata.ControllerGeneration = ctrl.Generation()
	if err := st.UpdateSession(ctx, record); err != nil {
		t.Fatal(err)
	}
	wait := func(turnID string) string {
		t.Helper()
		ticker := time.NewTicker(50 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				t.Fatal("live turn did not settle:", ctx.Err())
			case <-ticker.C:
			}
			conv, err := st.ConversationForSession(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := st.LoadConversationSnapshot(ctx, conv.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, turn := range rows.Turns {
				if turn.ID != turnID {
					continue
				}
				if turn.State == domain.TurnStateFailed || turn.State == domain.TurnStateInterrupted {
					t.Fatalf("live turn ended with %s", turn.State)
				}
				if turn.State == domain.TurnStateCompleted {
					var answer strings.Builder
					for _, m := range rows.Messages {
						if m.TurnID == turnID && m.Role == domain.MessageRoleAssistant {
							answer.WriteString(m.Text)
						}
					}
					return answer.String()
				}
			}
		}
	}
	first, err := svc.Send(ctx, id, ports.ChatUserMessage{Text: "Remember my user marker " + userFact + ". Use Read to read transfer-fixture.txt and remember its tool marker. Reply only STORED, without repeating either marker.", Origin: domain.MessageOriginHuman, ClientMessageID: "source"})
	if err != nil {
		t.Fatal(err)
	}
	if answer := wait(first.ID); !strings.Contains(answer, "STORED") {
		t.Fatal("Claude did not acknowledge the fixture")
	}
	owner, _, err := st.GetSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	exported, err := claudecode.New().ExportConversation(ctx, ports.ConversationExportRequest{NativeSessionRef: ports.NativeSessionRef{NativeSessionID: owner.Metadata.ProviderConversationID, ConfigDir: account}, Workspace: root})
	if err != nil {
		t.Fatal("export actual Claude transcript:", err)
	}
	tools, thinking := 0, 0
	for _, m := range exported.Messages {
		for _, b := range m.Blocks {
			if b.Type == "tool_result" {
				text := b.Text
				for _, part := range b.Content {
					text += part.Text
				}
				if strings.Contains(text, toolFact) {
					tools++
				}
			}
			if b.Type == "text" && strings.HasPrefix(b.Text, "[Historical Claude thinking]\n") {
				thinking++
			}
		}
	}
	if err := os.Remove(filepath.Join(root, "transfer-fixture.txt")); err != nil {
		t.Fatal(err)
	}
	if tools == 0 || len(exported.Provenance) == 0 {
		t.Fatal("real source did not exercise a tool result and context attachments")
	}
	t.Logf("real Claude export: %d messages, %d provenance records, %d thinking blocks, %d matching tool results", len(exported.Messages), len(exported.Provenance), thinking, tools)
	followup := "What exact user marker and tool marker did I ask you to remember? Reply with only those two values from history; do not read files or use tools."
	turn, switched, err := svc.SwitchProviderAndSend(ctx, id, domain.ProviderSwitchRequest{TargetHarness: domain.HarnessDeepSeek, TransferMode: "full", Model: `["transfer-live","deepseek-v4.1-flash"]`, IdempotencyKey: "switch"}, ports.ChatUserMessage{Text: followup, Origin: domain.MessageOriginHuman, ClientMessageID: "switch"})
	if err != nil || !switched {
		t.Fatalf("real AO switch: switched=%v err=%v", switched, err)
	}
	assertRecall := func(answer string) {
		t.Helper()
		if !strings.Contains(answer, userFact) || !strings.Contains(answer, toolFact) {
			t.Fatal("DeepSeek did not recall both historical markers")
		}
	}
	assertRecall(wait(turn.ID))
	if err := svc.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := persistenthost.Shutdown(ctx, root, string(id)); err != nil {
		t.Fatal(err)
	}
	owner, _, err = st.GetSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Harness = domain.HarnessDeepSeek
	cfg.ProviderConversationID = owner.Metadata.ProviderConversationID
	if _, err := svc.Start(ctx, cfg); err != nil {
		t.Fatal("cold resume:", err)
	}
	second, err := svc.Send(ctx, id, ports.ChatUserMessage{Text: followup, Origin: domain.MessageOriginHuman, ClientMessageID: "resumed"})
	if err != nil {
		t.Fatal(err)
	}
	assertRecall(wait(second.ID))
	conv, err := st.ConversationForSession(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := st.LoadConversationSnapshot(ctx, conv.ID)
	if err != nil || rows.ActiveBranch.Strategy != domain.ConversationBranchStrategyFullTransfer || rows.ActiveBranch.TransferManifest == "" || len(rows.Turns) != 3 {
		t.Fatalf("real switch lost strict manifest or duplicated turns: %v", err)
	}
	for _, activity := range rows.Activities {
		if activity.TurnID != turn.ID && activity.TurnID != second.ID {
			continue
		}
		switch activity.Kind {
		case domain.ActivityKindCommand, domain.ActivityKindFileChange, domain.ActivityKindMCPTool:
			t.Fatal("DeepSeek used tools instead of answering from retained history")
		}
	}
	t.Log("real Claude → AO full switch → DeepSeek V4.1 Flash: user/tool recall and cold resume passed without new tools")
}

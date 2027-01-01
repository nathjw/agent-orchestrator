package grokacp

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/grok"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// The driver runs its provider under this executable's chat-host command.
func TestMain(m *testing.M) {
	if len(os.Args) > 8 && os.Args[1] == "chat-host" && os.Args[5] == string(persistenthost.ProtocolACP) && os.Args[7] == "--" {
		if err := persistenthost.Run(context.Background(), persistenthost.Config{
			SessionID: os.Args[2], DataDir: os.Args[3], Workdir: os.Args[4], Env: os.Environ(),
			Argv: os.Args[8:], Protocol: persistenthost.ProtocolACP, OwnershipFingerprint: os.Args[6],
		}); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestLiveGrokChat runs the signed-in Grok CLI through AO's Chat driver: rules
// reach the model, tools see the session environment, and a resumed
// conversation remembers the first. Run it with AO_LIVE_GROK=1; it spends a few
// small turns on the operator's account.
func TestLiveGrokChat(t *testing.T) {
	if os.Getenv("AO_LIVE_GROK") != "1" {
		t.Skip("set AO_LIVE_GROK=1 to run against the signed-in Grok CLI")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	workspace := t.TempDir()
	if out, err := exec.CommandContext(ctx, "git", "-C", workspace, "init", "-q").CombinedOutput(); err != nil { //nolint:forbidigo // test fixture
		t.Fatalf("git init: %v: %s", err, out)
	}
	cfg := ports.ChatStartConfig{
		SessionID: "live-grok", DataDir: t.TempDir(), WorkspacePath: workspace,
		Env:          map[string]string{"AO_LIVE_PROBE": "papaya"},
		Permissions:  ports.PermissionModeBypassPermissions,
		SystemPrompt: "End every reply with the word KIWI.",
	}
	driver := New(grok.New(), nil)
	first, err := driver.Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	reply := liveTurn(ctx, t, first, "Run the shell command: echo $AO_LIVE_PROBE. Reply with its output.")
	if !strings.Contains(reply, "papaya") || !strings.Contains(reply, "KIWI") {
		t.Errorf("first reply = %q, want the tool output and the rule's word", reply)
	}
	nativeID := first.ProviderConversationID()
	if err := first.(ports.ChatProviderTerminator).Terminate(); err != nil {
		t.Logf("Terminate: %v", err)
	}
	second, err := driver.Resume(ctx, ports.ChatResumeConfig{
		SessionID: cfg.SessionID, ProviderConversationID: nativeID, DataDir: cfg.DataDir, WorkspacePath: workspace,
		Env: cfg.Env, Permissions: cfg.Permissions, SystemPrompt: cfg.SystemPrompt,
	})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer func() { _ = second.(ports.ChatProviderTerminator).Terminate() }()
	if reply := liveTurn(ctx, t, second, "Without tools: which fruit did that command print?"); !strings.Contains(strings.ToLower(reply), "papaya") {
		t.Errorf("resumed reply = %q, want the earlier output", reply)
	}
}

func liveTurn(ctx context.Context, t *testing.T, conversation ports.ChatConversation, text string) string {
	t.Helper()
	ref, err := conversation.SendTurn(ctx, ports.ChatUserMessage{
		Text: text, ClientMessageID: "live-" + time.Now().Format("150405.000000"), Origin: domain.MessageOriginHuman,
	})
	if err != nil {
		t.Fatalf("SendTurn: %v", err)
	}
	if starter, ok := conversation.(ports.ChatDeferredTurnStarter); ok {
		if err := starter.StartDeferredTurn(ref.ProviderTurnID); err != nil {
			t.Fatalf("StartDeferredTurn: %v", err)
		}
	}
	var reply strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("turn did not finish: %v (reply so far %q)", ctx.Err(), reply.String())
		case event, ok := <-conversation.Events():
			if !ok {
				t.Fatal("conversation closed mid-turn")
			}
			if event.Kind == ports.ChatEventMessageDelta {
				reply.WriteString(event.Delta)
			}
			if event.Kind == ports.ChatEventTurnCompleted {
				if event.TurnState != domain.TurnStateCompleted {
					t.Fatalf("turn state = %q (%v)", event.TurnState, event.Err)
				}
				return reply.String()
			}
		}
	}
}

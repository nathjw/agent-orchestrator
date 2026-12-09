package deepseekharnessacp

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// The production daemon re-execs itself as chat-host. Let this opt-in live-test
// binary serve that same hidden command when the native driver starts its host.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "chat-host" {
		if len(os.Args) < 9 || os.Args[5] != "acp" || os.Args[7] != "--" {
			os.Exit(2)
		}
		err := persistenthost.Run(context.Background(), persistenthost.Config{
			SessionID: os.Args[2], DataDir: os.Args[3], Workdir: os.Args[4],
			Protocol: persistenthost.ProtocolACP, OwnershipFingerprint: os.Args[6],
			Env: os.Environ(), Argv: os.Args[8:],
		})
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// TestLiveDeepSeekACPModelCatalog drives the installed DeepSeek Harness through
// AO's own ACP client and asserts the contract this binding depends on: the
// session advertises a model select plus the reasoning_effort select, and every
// model it offers carries the opaque JSON-array value AO passes back.
//
// It is opt-in because it needs a real `dsh` install with a working model route:
//
//	AO_LIVE_DEEPSEEK=1 go test ./internal/adapters/chatdriver/deepseekharnessacp/ -run Live -v
func TestLiveDeepSeekACPModelCatalog(t *testing.T) {
	if os.Getenv("AO_LIVE_DEEPSEEK") != "1" {
		t.Skip("set AO_LIVE_DEEPSEEK=1 to test the installed DeepSeek Harness")
	}
	binary, err := exec.LookPath("dsh")
	if err != nil {
		t.Fatalf("resolve DeepSeek Harness: %v", err)
	}
	workdir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	options, err := acpdriver.DiscoverConfigOptions(ctx, acpdriver.Launch{
		Command: binary,
		Args:    []string{"--profile", acpProfile},
	}, workdir, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		t.Fatalf("discover DeepSeek Harness ACP options: %v", err)
	}

	model := findOption(options, "model")
	if model == nil {
		t.Fatalf("session advertises no model option: %#v", options)
	}
	if model.Type != ports.ChatConfigOptionSelect {
		t.Fatalf("model option type = %q, want select", model.Type)
	}
	if len(model.Choices) == 0 {
		t.Fatal("model option offers no choices")
	}
	if model.Current.Select == "" {
		t.Fatal("model option has no current value")
	}
	for _, choice := range model.Choices {
		// AO stores the advertised value verbatim and sends it back, so the
		// JSON-array shape is a contract, not a formatting preference.
		if len(choice.Value) == 0 || choice.Value[0] != '[' || choice.Value[len(choice.Value)-1] != ']' {
			t.Fatalf("model choice %q is not a JSON array value", choice.Value)
		}
	}

	effort := findOption(options, "reasoning_effort")
	if effort == nil {
		t.Fatalf("session advertises no reasoning_effort option: %#v", options)
	}
	if effort.Type != ports.ChatConfigOptionSelect || len(effort.Choices) == 0 {
		t.Fatalf("reasoning_effort offers no select choices: %#v", effort)
	}
}

func findOption(options []ports.ChatConfigOption, id string) *ports.ChatConfigOption {
	for i := range options {
		if options[i].ID == id {
			return &options[i]
		}
	}
	return nil
}

// This separately gated test sends one real prompt through AO's native driver,
// including advertised-option validation after switching away from the default.
func TestLiveDeepSeekSelectedModelAndEffort(t *testing.T) {
	model := os.Getenv("AO_LIVE_DEEPSEEK_MODEL")
	if model == "" {
		t.Skip("set AO_LIVE_DEEPSEEK_MODEL to an advertised route to send a real prompt")
	}
	effort := os.Getenv("AO_LIVE_DEEPSEEK_EFFORT")
	if effort == "" {
		t.Fatal("AO_LIVE_DEEPSEEK_EFFORT must name a published choice")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	driver := New(deepseekharness.New(), slog.New(slog.DiscardHandler))
	dataDir := t.TempDir()
	conv, err := driver.Start(ctx, ports.ChatStartConfig{
		SessionID: "live-chat-selection", DataDir: dataDir, WorkspacePath: t.TempDir(),
		Model: model, Effort: effort, Env: map[string]string{"DSH_TELEMETRY_DISABLED": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = conv.Close()
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := persistenthost.Shutdown(stopCtx, dataDir, "live-chat-selection"); err != nil {
			t.Errorf("stop live test host: %v", err)
		}
	}()
	ref, err := conv.SendTurn(ctx, ports.ChatUserMessage{Text: "Do not call tools. Reply with exactly AO_DSH_CHAT_SELECTION_OK.", Origin: domain.MessageOriginHuman})
	if err != nil {
		t.Fatal(err)
	}
	if starter, ok := conv.(ports.ChatDeferredTurnStarter); ok {
		if err := starter.StartDeferredTurn(ref.ProviderTurnID); err != nil {
			t.Fatal(err)
		}
	}
	var reply strings.Builder
	for {
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case event, ok := <-conv.Events():
			if !ok {
				t.Fatal("chat stream closed before completion")
			}
			switch event.Kind {
			case ports.ChatEventMessageDelta:
				reply.WriteString(event.Delta)
			case ports.ChatEventMessageCompleted:
				reply.WriteString(event.Text)
			case ports.ChatEventTurnCompleted:
				if event.TurnState != domain.TurnStateCompleted || !strings.Contains(reply.String(), "AO_DSH_CHAT_SELECTION_OK") {
					t.Fatalf("selected DSH route did not complete with expected marker: state=%s failure=%s", event.TurnState, event.FailureCode)
				}
				return
			}
		}
	}
}

// Exercise the installed harness with the actual reviewer overlay, without
// spending a model request. This is startup/recovery evidence, not inference.
func TestLiveDeepSeekReviewerStartupAndResume(t *testing.T) {
	if os.Getenv("AO_LIVE_DEEPSEEK") != "1" {
		t.Skip("set AO_LIVE_DEEPSEEK=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	dataDir, work := t.TempDir(), t.TempDir()
	driver := New(deepseekharness.New(), slog.New(slog.DiscardHandler))
	env := map[string]string{"DSH_TELEMETRY_DISABLED": "1", "AO_REVIEW_SESSION_ID": "live-review", "AO_REVIEW_WORKER_SESSION_ID": "fixture-worker"}
	cfg := ports.ChatStartConfig{SessionID: "live-review", DataDir: dataDir, WorkspacePath: work, ReadOnly: true, Permissions: ports.PermissionModeDefault, Env: env}
	conv, err := driver.Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		stopCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := persistenthost.Shutdown(stopCtx, dataDir, "live-review"); err != nil {
			t.Error(err)
		}
	}()
	id := conv.ProviderConversationID()
	if id == "" {
		t.Fatal("missing native reviewer identity")
	}
	if err := conv.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, err := driver.Resume(ctx, ports.ChatResumeConfig{SessionID: cfg.SessionID, DataDir: dataDir, WorkspacePath: work, ReadOnly: true, Permissions: cfg.Permissions, Env: env, ProviderConversationID: id})
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if resumed.ProviderConversationID() != id {
		t.Fatal("reviewer recovery replaced native identity")
	}
	t.Log("installed DSH accepted restricted reviewer overlay and resumed the same native session")
}

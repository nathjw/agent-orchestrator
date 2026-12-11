package deepseekharnessacp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Real ACP, native persistence and Terminal bridge; model responses are local
// synthetic SSE. No credentials, external model or running AO daemon is used.
func TestInstalledWorkerPolicyChatTerminalHandoff(t *testing.T) {
	if os.Getenv("AO_TEST_DSH_POLICY") != "1" {
		t.Skip("set AO_TEST_DSH_POLICY=1")
	}
	root := t.TempDir()
	home := filepath.Join(root, "dsh")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var captured []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured = raw
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"policy verified\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"fixture\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":3,\"total_tokens\":13}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	patch := []map[string]any{
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"fixture-local": map[string]any{"api": "openai-completions", "apiKeyEnv": "AO_POLICY_FIXTURE_KEY", "baseURL": server.URL + "/v1", "defaultMaxTokens": 2048, "models": []map[string]any{{"id": "fixture", "contextWindow": 1047552, "maxTokens": 2048}}}}}},
		{"id": "acp", "config": map[string]any{"provider": "fixture-local", "model": "fixture"}},
		{"id": "sandbox-policy", "config": map[string]any{"mode": "read-only"}},
		{"id": "approval", "config": map[string]any{"policy": "never"}},
	}
	raw, _ := json.Marshal(patch)
	if err := os.WriteFile(filepath.Join(home, "cordis.patch.yml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DSH_HOME": home, "DSH_TELEMETRY_DISABLED": "1", "AO_POLICY_FIXTURE_KEY": "synthetic", "AO_RUN_FILE": filepath.Join(root, "no-daemon")}
	driver := New(transferTestPlugin{deepseekharness.New()}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	start := ports.ChatStartConfig{SessionID: "worker", ProviderScopeID: "scope", DataDir: root, WorkspacePath: root, Env: env, Permissions: ports.PermissionModeDefault, SystemPrompt: "CHAT_STANDING {{literal}} 日本語"}
	conv, err := driver.Start(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = persistenthost.Shutdown(context.Background(), root, "worker") }()
	standing := start.SystemPrompt
	check := func(want string) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		// Inspect the latest runtime context, not historical mode notices.
		var request struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			}
		}
		if err := json.Unmarshal(captured, &request); err != nil {
			t.Fatal(err)
		}
		latest := ""
		found := 0
		for _, m := range request.Messages {
			var content string
			_ = json.Unmarshal(m.Content, &content)
			for _, other := range []string{start.SystemPrompt, "TASK_STANDING {{literal}} 日本語", "TERMINAL_STANDING {{literal}} 日本語"} {
				if other != standing && strings.Contains(content, other) {
					t.Fatal("stale or another task standing instructions reached model")
				}
			}
			if strings.Contains(content, standing) {
				if m.Role != "system" {
					t.Fatal("standing instructions leaked into conversation")
				}
				found += strings.Count(content, standing)
			}
			if bytes.Contains(m.Content, []byte("Current DSH file policy:")) {
				latest = string(m.Content)
			}
		}
		if found != 1 {
			t.Fatalf("native system instructions occurrences=%d, want 1", found)
		}
		if !strings.Contains(latest, "Current DSH file policy: "+want+".") {
			t.Fatalf("latest policy context: %s; want %s", latest, want)
		}
	}
	turn := func(mode ports.PermissionMode, want string) {
		t.Helper()
		ref, err := conv.SendTurn(ctx, ports.ChatUserMessage{Text: "Report policy fixture", Settings: ports.ChatTurnSettings{Approval: mode}})
		if err != nil {
			t.Fatal(err)
		}
		if err := conv.(ports.ChatDeferredTurnStarter).StartDeferredTurn(ref.ProviderTurnID); err != nil {
			t.Fatal(err)
		}
		completed := false
		for {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case event, ok := <-conv.Events():
				if !ok {
					t.Fatal("event stream closed")
				}
				if event.Kind == ports.ChatEventTurnCompleted {
					if event.TurnState != domain.TurnStateCompleted {
						t.Fatalf("failed turn: %+v", event)
					}
					completed = true
					if ack, ok := conv.(ports.ChatProviderEventAcknowledger); ok {
						if err := ack.AcknowledgeProviderEvent(ctx, event.ProviderEventID); err != nil {
							t.Fatal(err)
						}
					}
				}
				if completed && event.Kind == ports.ChatEventControllerState && event.ControllerState == ports.ChatControllerReady {
					check(want)
					return
				}
			}
		}
	}
	turn(ports.PermissionModeDefault, "read-only")
	turn(ports.PermissionModeAuto, "workspace-write")
	// A second AO task agent shares the checkout and native home, but owns an
	// independent provider and instruction snapshot.
	parent := conv
	task := start
	task.SessionID = "task-agent"
	task.ProviderScopeID = "task-scope"
	task.SystemPrompt = "TASK_STANDING {{literal}} 日本語"
	conv, err = driver.Start(ctx, task)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = persistenthost.Shutdown(context.Background(), root, "task-agent") }()
	standing = task.SystemPrompt
	turn(ports.PermissionModeDefault, "read-only")
	if err := conv.(ports.ChatProviderTerminator).Terminate(); err != nil {
		t.Fatal(err)
	}
	conv = parent
	standing = start.SystemPrompt
	turn(ports.PermissionModeAuto, "workspace-write")
	native := conv.ProviderConversationID()
	if err := conv.Close(); err != nil {
		t.Fatal(err)
	}
	resume := ports.ChatResumeConfig{SessionID: start.SessionID, ProviderScopeID: start.ProviderScopeID, DataDir: root, WorkspacePath: root, Env: env, ProviderConversationID: native, Permissions: ports.PermissionModeBypassPermissions, HasPriorTurns: true, SystemPrompt: start.SystemPrompt}
	conv, err = driver.Resume(ctx, resume)
	if err != nil {
		t.Fatal(err)
	}
	if !conv.(ports.ChatLiveReconnector).ReconnectedLive() {
		t.Fatal("expected provider reuse")
	}
	if err := conv.(ports.ChatLiveReconnectActivator).ActivateLiveReconnect(ctx, ""); err != nil {
		t.Fatal(err)
	}
	turn(ports.PermissionModeBypassPermissions, "danger-full-access")
	if err := conv.(ports.ChatProviderHibernator).Hibernate(); err != nil {
		t.Fatal(err)
	}
	resume.Permissions = ports.PermissionModeAcceptEdits
	conv, err = driver.Resume(ctx, resume)
	if err != nil {
		t.Fatal(err)
	}
	turn(ports.PermissionModeAcceptEdits, "workspace-write")
	if err := conv.(ports.ChatProviderHibernator).Hibernate(); err != nil {
		t.Fatal(err)
	}
	// Open the same native identity through the actual managed Terminal bridge.
	argv, ok, err := deepseekharness.New().GetRestoreCommand(ctx, ports.RestoreConfig{DataDir: root, Session: ports.SessionRef{ID: "worker", Metadata: map[string]string{ports.MetadataKeyAgentSessionID: native}}, Permissions: ports.PermissionModeBypassPermissions, Prompt: "Terminal policy fixture", SystemPrompt: "TERMINAL_STANDING {{literal}} 日本語"})
	if err != nil || !ok {
		t.Fatal(argv, ok, err)
	}
	configRaw, err := os.ReadFile(argv[2])
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]any
	if err = json.Unmarshal(configRaw, &config); err != nil {
		t.Fatal(err)
	}
	// Replace only the AO hook executable with an inert scratch helper.
	config["ao"] = os.DevNull
	configRaw, _ = json.Marshal(config)
	if err = os.WriteFile(argv[2], configRaw, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	cmd.Stdin = strings.NewReader("/exit\n")
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "AO_") && !strings.HasPrefix(value, "DSH_") {
			cmd.Env = append(cmd.Env, value)
		}
	}
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	output, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(output), "policy verified") {
		t.Fatalf("terminal: %v\n%s", err, output)
	}
	standing = "TERMINAL_STANDING {{literal}} 日本語"
	check("danger-full-access")
	standing = start.SystemPrompt
	resume.Permissions = ports.PermissionModeDefault
	conv, err = driver.Resume(ctx, resume)
	if err != nil {
		t.Fatal(err)
	}
	turn(ports.PermissionModeDefault, "danger-full-access")
	if err := conv.(ports.ChatProviderTerminator).Terminate(); err != nil {
		t.Fatal(err)
	}
}

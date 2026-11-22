package opencodev2acp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/opencodev2"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Opt-in boundary check against a real installed OpenCode 2. A local scripted
// model selects exact tool calls; no account, external API or real checkout is
// used. Ordinary unit tests never make network requests for this fixture.
func TestLiveOpenCodeV2ReviewerPermissions(t *testing.T) {
	if os.Getenv("AO_LIVE_OPENCODE_V2_REVIEWER") != "1" {
		t.Skip("set AO_LIVE_OPENCODE_V2_REVIEWER=1")
	}
	binary := os.Getenv("AO_LIVE_OPENCODE_V2_BIN")
	if binary == "" {
		t.Fatal("AO_LIVE_OPENCODE_V2_BIN is required")
	}
	for _, mode := range []ports.PermissionMode{ports.PermissionModeDefault, ports.PermissionModeBypassPermissions} {
		t.Run(string(mode), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			var mu sync.Mutex
			outputs := map[string]string{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Tools    []json.RawMessage `json:"tools"`
					Messages []struct {
						Role    string          `json:"role"`
						Content json.RawMessage `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				last := -1
				for i, m := range request.Messages {
					if m.Role == "user" {
						last = i
					}
				}
				user, tool := "", ""
				if last >= 0 {
					user = string(request.Messages[last].Content)
					for _, m := range request.Messages[last+1:] {
						if m.Role == "tool" {
							tool += string(m.Content)
						}
					}
				}
				w.Header().Set("Content-Type", "text/event-stream")
				send := func(delta map[string]any, finish any) {
					raw, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
					fmt.Fprintf(w, "data: %s\n\n", raw)
				}
				if len(request.Tools) > 0 && tool == "" {
					command := "git branch -a"
					if strings.Contains(user, "write-check") {
						command = "printf changed > reviewer-write.txt"
					}
					args, _ := json.Marshal(map[string]string{"command": command, "description": "Reviewer policy fixture"})
					send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "review-tool", "type": "function", "function": map[string]any{"name": "shell", "arguments": string(args)}}}}, nil)
					send(map[string]any{}, "tool_calls")
				} else {
					if tool != "" {
						mu.Lock()
						outputs[user] = tool
						mu.Unlock()
					}
					send(map[string]any{"role": "assistant", "content": "Reviewer policy check complete."}, nil)
					send(map[string]any{}, "stop")
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer server.Close()
			isolateOpenCodeV2(t, binary, server.URL)
			t.Cleanup(func() { _ = exec.Command(binary, "service", "stop").Run() })
			work := t.TempDir()
			cmd := exec.CommandContext(ctx, "git", "init", "-b", "main", work)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, out)
			}
			cmd = exec.CommandContext(ctx, "git", "-C", work, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-qm", "fixture")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git fixture: %v %s", err, out)
			}
			cfg := ports.ChatStartConfig{SessionID: "review-live", DataDir: t.TempDir(), WorkspacePath: work, Env: liveEnv(), Permissions: mode, ReadOnly: mode == ports.PermissionModeDefault, SystemPrompt: "Review the fixture.", Model: "lab/m"}
			cfg.Env["AO_REVIEW_SESSION_ID"] = "review-live"
			cfg.Env["AO_REVIEW_TASK_PROMPT_ROOT"] = filepath.Join(cfg.DataDir, "prompts")
			driver := New(opencodev2.New(), nil)
			conversation, err := driver.Start(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conversation.(ports.ChatProviderTerminator).Terminate() }()
			for _, text := range []string{"inspect-check", "write-check"} {
				sendLiveTurn(ctx, t, conversation, text)
				for {
					event := nextLiveEvent(ctx, t, conversation)
					if event.Kind == ports.ChatEventApprovalRequested {
						t.Fatal("reviewer policy unexpectedly parked for approval")
					}
					if event.Kind == ports.ChatEventTurnCompleted {
						break
					}
				}
			}
			_, err = os.Stat(filepath.Join(work, "reviewer-write.txt"))
			if mode == ports.PermissionModeDefault && !os.IsNotExist(err) {
				t.Fatal("restricted reviewer wrote a file")
			}
			if mode == ports.PermissionModeBypassPermissions && err != nil {
				t.Fatalf("bypass reviewer could not write: %v", err)
			}
			mu.Lock()
			count := len(outputs)
			for user, output := range outputs {
				if strings.Contains(user, "inspect-check") && (!strings.Contains(output, "main") || strings.Contains(output, "permission.rejected")) {
					t.Errorf("inspection failed: %s", output)
				}
			}
			mu.Unlock()
			if count != 2 {
				t.Fatalf("model received %d tool outcomes, want 2", count)
			}
			providerID := conversation.ProviderConversationID()
			if err := conversation.Close(); err != nil {
				t.Fatal(err)
			}
			resumed, err := driver.Resume(ctx, ports.ChatResumeConfig{SessionID: cfg.SessionID, DataDir: cfg.DataDir, WorkspacePath: cfg.WorkspacePath, Env: cfg.Env, Permissions: cfg.Permissions, ReadOnly: cfg.ReadOnly, SystemPrompt: cfg.SystemPrompt, ProviderConversationID: providerID, HasPriorTurns: true})
			if err != nil {
				t.Fatalf("reviewer resume: %v", err)
			}
			defer func() { _ = resumed.(ports.ChatProviderTerminator).Terminate() }()
			if resumed.ProviderConversationID() != providerID {
				t.Fatal("reviewer resume changed provider identity")
			}
		})
	}
}

// This separate opt-in uses the operator's configured local model. The config
// is copied into a scratch profile and never printed; no review is published.
func TestLiveOpenCodeV2ReviewerLocalModel(t *testing.T) {
	configPath := os.Getenv("AO_LIVE_REVIEW_LOCAL_MODEL_CONFIG")
	if configPath == "" {
		t.Skip("set AO_LIVE_REVIEW_LOCAL_MODEL_CONFIG for the local-model smoke")
	}
	binary := os.Getenv("AO_LIVE_OPENCODE_V2_BIN")
	if binary == "" {
		t.Fatal("missing AO_LIVE_OPENCODE_V2_BIN")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	model := os.Getenv("AO_LIVE_REVIEW_LOCAL_MODEL")
	if model == "" {
		model = "litellm/deepseek-v4.1-flash"
	}
	settings["model"] = model
	settings["small_model"] = model
	isolateOpenCodeV2(t, binary, "http://127.0.0.1:1")
	t.Cleanup(func() { _ = exec.Command(binary, "service", "stop").Run() })
	raw, err = json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode", "opencode.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "fixture.txt"), []byte("reviewer-ready"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := liveEnv()
	env["AO_REVIEW_SESSION_ID"] = "local-model-review"
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conversation, err := New(opencodev2.New(), nil).Start(ctx, ports.ChatStartConfig{SessionID: "review-local-model", DataDir: t.TempDir(), WorkspacePath: work, Env: env, Model: model, Effort: "low", Permissions: ports.PermissionModeDefault, ReadOnly: true, SystemPrompt: "You are reviewing an isolated fixture. Do not contact GitHub or modify files."})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conversation.(ports.ChatProviderTerminator).Terminate() }()
	sendLiveTurn(ctx, t, conversation, "Read fixture.txt using your read tool. Reply with only its contents.")
	var answer strings.Builder
	for {
		event := nextLiveEvent(ctx, t, conversation)
		if event.Kind == ports.ChatEventMessageDelta {
			answer.WriteString(event.Delta)
		}
		if event.Kind == ports.ChatEventTurnCompleted {
			break
		}
	}
	if !strings.Contains(strings.ToLower(answer.String()), "reviewer-ready") {
		t.Fatal("local model did not return the fixture content")
	}
}

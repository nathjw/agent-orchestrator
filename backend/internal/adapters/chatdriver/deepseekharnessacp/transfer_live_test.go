package deepseekharnessacp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type transferTestPlugin struct{ *deepseekharness.Plugin }

func (p transferTestPlugin) AuthStatus(context.Context) (ports.AgentAuthStatus, error) {
	return ports.AgentAuthStatusAuthorized, nil
}

// Full installed ACP loop, synthetic source and local HTTP only. No production
// session/profile, paid model, or host daemon is involved. The subagent case
// executes only native delegation against the disposable model fixture.
func TestInstalledTransferACPRequest(t *testing.T)      { testInstalledTransfer(t, false, 1047552, false) }
func TestInstalledTransferSwitchRequest(t *testing.T)   { testInstalledTransfer(t, true, 1047552, false) }
func TestInstalledTransferRefusesCapacity(t *testing.T) { testInstalledTransfer(t, true, 64, false) }
func TestInstalledTransferNativeSubagent(t *testing.T) {
	testInstalledTransfer(t, false, 1047552, true)
}
func testInstalledTransfer(t *testing.T, throughService bool, capacity int, delegate bool) {
	if os.Getenv("AO_TEST_DSH_NATIVE_TRANSFER") != "1" {
		t.Skip("opt in installed DSH ACP contract")
	}
	root := t.TempDir()
	home := filepath.Join(root, "dsh")
	account := filepath.Join(root, "claude")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(account, "projects", "fixture")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	nativeID := "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	long := "early-CEDAR " + strings.Repeat("retained text ", 4000) + "middle-OTTER " + strings.Repeat("late text ", 4000) + "late-VIOLET"
	tool := "tool-QUARTZ " + strings.Repeat("completed result ", 1500)
	var source []byte
	contextParent := ""
	for _, kind := range []string{"environment", "model", "deferred_tools_delta", "agent_listing_delta", "mcp_instructions_delta", "skill_listing", "auto_mode", "instructions", "session_context", "date", "credential_org", "prompt_snapshot", "remote_session_change", "deferred_tools_record"} {
		raw, _ := json.Marshal(map[string]any{"type": "attachment", "uuid": kind, "parentUuid": contextParent, "sessionId": nativeID, "cwd": root, "attachment": map[string]any{"type": kind, "content": "SOURCE_CONTEXT_ONLY"}})
		source = append(source, raw...)
		source = append(source, '\n')
		contextParent = kind
	}
	thinking := "Historical fixture thought: reasoning-AMBER"
	for i, m := range []map[string]any{
		{"role": "user", "content": long},
		{"role": "assistant", "id": "assistant-call", "content": []map[string]any{{"type": "thinking", "thinking": thinking, "signature": "SOURCE_SIGNATURE_ONLY"}, {"type": "tool_use", "id": "historical-read", "name": "Read", "input": map[string]any{"file_path": "must-not-execute"}}}, "stop_reason": "tool_use"},
		{"role": "user", "content": []map[string]any{{"type": "tool_result", "tool_use_id": "historical-read", "content": tool}}},
		{"role": "assistant", "id": "assistant-final", "content": []map[string]any{{"type": "text", "text": "final historical response"}}, "stop_reason": "end_turn"},
	} {
		parent := contextParent
		if i > 0 {
			parent = fmt.Sprint(i - 1)
		}
		raw, _ := json.Marshal(map[string]any{"type": m["role"], "uuid": fmt.Sprint(i), "parentUuid": parent, "sessionId": nativeID, "cwd": root, "timestamp": "2026-12-09T01:00:00Z", "message": m})
		source = append(source, raw...)
		source = append(source, '\n')
	}
	mode, _ := json.Marshal(map[string]any{"type": "mode", "mode": "normal", "sessionId": nativeID})
	source = append(source, mode...)
	source = append(source, '\n')
	if err := os.WriteFile(filepath.Join(dir, nativeID+".jsonl"), source, 0o600); err != nil {
		t.Fatal(err)
	}
	exported, err := claudecode.New().ExportConversation(t.Context(), ports.ConversationExportRequest{NativeSessionRef: ports.NativeSessionRef{NativeSessionID: nativeID, ConfigDir: account}, Workspace: root})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var captured [][]byte
	liveURL := os.Getenv("AO_TRANSFER_LIVE_URL")
	liveModel := os.Getenv("AO_TRANSFER_LIVE_MODEL")
	modelID := "fixture"
	if liveURL != "" {
		if liveModel != "deepseek-v4.1-flash" {
			t.Fatal("live transfer test requires selected deepseek-v4.1-flash model")
		}
		modelID = liveModel
	}
	childDispatched := make(chan struct{})
	var childOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
		mu.Lock()
		captured = append(captured, raw)
		mu.Unlock()
		if delegate {
			if !bytes.Contains(raw, []byte(long)) {
				if !bytes.Contains(raw, []byte("CHILD_DISPATCH_SENTINEL")) {
					t.Error("unexpected non-parent inference")
				}
				if bytes.Contains(raw, []byte("CURRENT_DSH_INSTRUCTIONS")) {
					t.Error("AO root instructions leaked into native subagent")
				}
				childOnce.Do(func() { close(childDispatched) })
			} else if !bytes.Contains(raw, []byte("new-delegation")) {
				args, _ := json.Marshal(map[string]string{"description": "Check isolated child dispatch", "name": "transfer-child", "prompt": "CHILD_DISPATCH_SENTINEL: acknowledge without tools"})
				chunk, _ := json.Marshal(map[string]any{"id": "delegate", "object": "chat.completion.chunk", "choices": []any{map[string]any{"index": 0, "delta": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "new-delegation", "type": "function", "function": map[string]any{"name": "subagent", "arguments": string(args)}}}}, "finish_reason": "tool_calls"}}})
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", chunk)
				return
			} else {
				select {
				case <-childDispatched:
				case <-time.After(5 * time.Second):
				}
			}
		}
		if liveURL != "" {
			upstream, err := http.NewRequestWithContext(r.Context(), http.MethodPost, liveURL+"/chat/completions", bytes.NewReader(raw))
			if err != nil {
				http.Error(w, "request construction failed", http.StatusInternalServerError)
				return
			}
			upstream.Header.Set("Content-Type", "application/json")
			upstream.Header.Set("Authorization", "Bearer "+os.Getenv("LITELLM_API_KEY"))
			response, err := http.DefaultClient.Do(upstream)
			if err != nil {
				http.Error(w, "configured gateway unavailable", http.StatusBadGateway)
				return
			}
			defer response.Body.Close()
			w.Header().Set("Content-Type", response.Header.Get("Content-Type"))
			w.WriteHeader(response.StatusCode)
			buffer := make([]byte, 4096)
			for {
				n, readErr := response.Body.Read(buffer)
				if n > 0 {
					_, _ = w.Write(buffer[:n])
					if flush, ok := w.(http.Flusher); ok {
						flush.Flush()
					}
				}
				if readErr != nil {
					break
				}
			}
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"transfer accepted\"},\"finish_reason\":null}]}\n\n")
		fmt.Fprint(w, "data: {\"id\":\"test\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":100,\"completion_tokens\":3,\"total_tokens\":103}}\n\ndata: [DONE]\n\n")
	}))
	defer server.Close()
	patch := []map[string]any{
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"fixture-local": map[string]any{"api": "openai-completions", "apiKeyEnv": "AO_TRANSFER_FIXTURE_KEY", "baseURL": server.URL + "/v1", "defaultMaxTokens": 2048, "models": []map[string]any{{"id": modelID, "contextWindow": capacity, "maxTokens": 2048}}}}}},
		{"id": "acp", "config": map[string]any{"provider": "fixture-local", "model": modelID}},
	}
	patchRaw, _ := json.Marshal(patch)
	if err = os.WriteFile(filepath.Join(home, "cordis.patch.yml"), patchRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DSH_HOME": home, "CLAUDE_CONFIG_DIR": account, "DSH_TELEMETRY_DISABLED": "1", "AO_TRANSFER_FIXTURE_KEY": "synthetic-key", "AO_RUN_FILE": filepath.Join(root, "no-daemon")}
	plugin := transferTestPlugin{deepseekharness.New()}
	driver := New(plugin, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	routeRaw, _ := json.Marshal([]string{"fixture-local", modelID})
	model := string(routeRaw)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	followup := "NEW_FOLLOWUP_ONCE: Reply with a JSON object containing the values associated with early, middle, late and tool in the retained conversation. Do not use tools."
	if delegate {
		followup = "NEW_FOLLOWUP_ONCE: use the native subagent tool for an isolated acknowledgement, then finish."
	}
	var reply strings.Builder
	if throughService {
		reply.WriteString(transferThroughService(ctx, t, driver, exported, root, env, model, followup, capacity == 64))
	} else {
		seed, err := driver.(ports.ChatConversationSeeder).ImportConversation(ctx, ports.ConversationSeedRequest{OperationID: "wire-test", Export: exported, Target: ports.ChatStartConfig{SessionID: "transfer-test", DataDir: root, WorkspacePath: root, Env: env, Model: model}})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = persistenthost.Shutdown(stop, root, "transfer-test")
		}()
		conv, err := driver.Resume(ctx, ports.ChatResumeConfig{FullTransfer: true, TransferDigest: seed.BundleDigest, SessionID: "transfer-test", ProviderConversationID: seed.NativeID, DataDir: root, WorkspacePath: root, Env: env, Model: model, Permissions: ports.PermissionModeDefault, SystemPrompt: "CURRENT_DSH_INSTRUCTIONS remain authoritative."})
		if err != nil {
			t.Fatal(err)
		}
		defer conv.Close()
		if !conv.Capabilities().Has(ports.ChatCapabilitySteer) || conv.Capabilities().Has(ports.ChatCapabilityCompaction) {
			t.Fatal("strict transfer should allow steering and retain the compaction restriction")
		}
		ref, err := conv.SendTurn(ctx, ports.ChatUserMessage{Text: followup, Origin: domain.MessageOriginHuman})
		if err != nil {
			t.Fatal(err)
		}
		if starter, ok := conv.(ports.ChatDeferredTurnStarter); ok {
			if err = starter.StartDeferredTurn(ref.ProviderTurnID); err != nil {
				t.Fatal(err)
			}
		}
		completed := false
		for !completed {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case event, ok := <-conv.Events():
				if !ok {
					t.Fatal("ACP stream ended")
				}
				if event.Kind == ports.ChatEventMessageDelta {
					reply.WriteString(event.Delta)
				}
				if event.Kind == ports.ChatEventTurnCompleted {
					if event.TurnState != domain.TurnStateCompleted {
						t.Fatalf("continuation failed: %+v", event)
					}
					completed = true
				}
			}
		}

	}
	mu.Lock()
	defer mu.Unlock()
	if capacity == 64 {
		if len(captured) != 0 {
			t.Fatal("capacity refusal dispatched inference")
		}
		return
	}
	wantRequests := 1
	if throughService {
		wantRequests = 2
	}
	if delegate {
		select {
		case <-childDispatched:
		default:
			t.Fatal("native subagent never reached adapter dispatch")
		}
		if len(captured) < 3 {
			t.Fatalf("expected parent, child and parent continuation, got %d", len(captured))
		}
	} else if len(captured) != wantRequests {
		t.Fatalf("requests=%d, want %d", len(captured), wantRequests)
	}
	var body struct {
		Messages []struct {
			Role       string          `json:"role"`
			Content    json.RawMessage `json:"content"`
			ToolCallID string          `json:"tool_call_id"`
			ToolCalls  []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
	}
	if err = json.Unmarshal(captured[0], &body); err != nil {
		t.Fatal(err)
	}
	foundLong, foundTool, foundFinal, foundFollowup, foundInstructions := false, false, false, 0, 0
	foundThinking := false
	positions := []int{-1, -1, -1, -1, -1}
	for i, m := range body.Messages {
		var text string
		_ = json.Unmarshal(m.Content, &text)
		if m.Role == "assistant" && text == "[Historical Claude thinking]\n"+thinking {
			foundThinking = true
		}
		if text == long {
			foundLong = true
			positions[0] = i
		}
		if text == tool && m.Role == "tool" && m.ToolCallID == "historical-read" {
			foundTool = true
			positions[2] = i
		}
		if text == "final historical response" {
			foundFinal = true
			positions[3] = i
		}
		if strings.Contains(text, followup) {
			positions[4] = i
		}
		for _, call := range m.ToolCalls {
			if call.ID == "historical-read" {
				if call.Function.Name != "Read" || !strings.Contains(call.Function.Arguments, "must-not-execute") {
					t.Fatal("historical tool call changed")
				}
				positions[1] = i
			}
		}
		foundFollowup += strings.Count(text, followup)
		foundInstructions += strings.Count(text, "CURRENT_DSH_INSTRUCTIONS")
	}
	if !foundThinking {
		t.Fatal("historical thinking did not reach the model as labelled assistant text")
	}
	for _, raw := range captured {
		if bytes.Contains(raw, []byte("SOURCE_CONTEXT_ONLY")) || bytes.Contains(raw, []byte("SOURCE_SIGNATURE_ONLY")) {
			t.Fatal("source context or reasoning signature leaked into model requests")
		}
	}
	if !foundLong || !foundTool || !foundFinal || foundFollowup != 1 || foundInstructions != 1 {
		t.Fatalf("request preservation: long=%v tool=%v final=%v followup=%d instructions=%d", foundLong, foundTool, foundFinal, foundFollowup, foundInstructions)
	}
	for i, position := range positions {
		if position < 0 || (i > 0 && position <= positions[i-1]) {
			t.Fatalf("wire role/tool ordering changed: %v", positions)
		}
	}
	if delegate {
		parentRequests := 0
		for _, raw := range captured {
			if bytes.Contains(raw, []byte(long)) {
				parentRequests++
				if !bytes.Contains(raw, []byte(tool)) {
					t.Fatal("parent continuation lost imported result")
				}
			}
		}
		if parentRequests < 2 {
			t.Fatal("parent did not continue after delegation")
		}
	}
	if throughService {
		if !bytes.Contains(captured[1], []byte("reasoning-AMBER")) {
			t.Fatal("cold resume lost historical thinking")
		}
		if bytes.Count(captured[1], []byte("CURRENT_DSH_INSTRUCTIONS")) != 1 || bytes.Count(captured[1], []byte("SECOND_FOLLOWUP_ONCE")) != 1 || bytes.Count(captured[1], []byte("NEW_FOLLOWUP_ONCE")) != 1 {
			t.Fatal("cold resume repeated standing instructions or follow-up")
		}
	}
	if liveURL != "" {
		for _, fact := range []string{"CEDAR", "OTTER", "VIOLET", "QUARTZ"} {
			if !strings.Contains(reply.String(), fact) {
				t.Fatalf("configured model failed recall for %s: %s", fact, reply.String())
			}
		}
		t.Logf("configured local model %s recalled all four facts: %s", modelID, reply.String())
	}
	sum := sha256.Sum256(captured[0])
	t.Logf("%d ACP inference requests; exact long text=%d bytes, tool result=%d bytes; first request digest=%s", len(captured), len(long), len(tool), hex.EncodeToString(sum[:]))
}

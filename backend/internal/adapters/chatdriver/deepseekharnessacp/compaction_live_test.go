package deepseekharnessacp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/persistenthost"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// Explicit opt-in: real installed DSH, real V4.1 Flash inference, isolated native
// and AO state. Never inherit the host's default model or session directory.
func TestLiveDSHManualCompaction(t *testing.T) {
	if os.Getenv("AO_TEST_DSH_COMPACTION") != "1" {
		t.Skip("set AO_TEST_DSH_COMPACTION=1 and AO_DSH_COMPACTION_URL for real V4.1 Flash verification")
	}
	url := os.Getenv("AO_DSH_COMPACTION_URL")
	if url == "" || os.Getenv("LITELLM_API_KEY") == "" {
		t.Fatal("explicit gateway URL and LITELLM_API_KEY required")
	}
	root := t.TempDir()
	home := filepath.Join(root, "dsh")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	const selected = "deepseek-v4.1-flash"
	patch := []map[string]any{
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"verification": map[string]any{
			"api": "openai-completions", "apiKeyEnv": "LITELLM_API_KEY", "baseURL": url,
			"compat": map[string]any{"thinkingFormat": "openai", "supportsReasoningEffort": true, "supportsDeveloperRole": false},
			"models": []map[string]any{{"id": selected, "contextWindow": 1047552, "maxTokens": 8192, "reasoningEfforts": map[string]string{"low": "low"}}},
		}}}},
		{"id": "acp", "config": map[string]any{"provider": "verification", "model": selected}},
		{"id": "agent-default-model", "config": map[string]any{"provider": "verification", "model": selected, "reasoningEffort": "low"}},
	}
	raw, _ := json.Marshal(patch)
	if err := os.WriteFile(filepath.Join(home, "cordis.patch.yml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DSH_HOME": home, "DSH_TELEMETRY_DISABLED": "1", "LITELLM_API_KEY": os.Getenv("LITELLM_API_KEY"), "AO_RUN_FILE": filepath.Join(root, "no-daemon")}
	model := `["verification","deepseek-v4.1-flash"]`
	plugin := transferTestPlugin{deepseekharness.New()}
	driver := New(plugin, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	start := ports.ChatStartConfig{SessionID: "compact-live", DataDir: root, WorkspacePath: root, Env: env, Model: model, Effort: "low", SystemPrompt: "Do not call tools. Follow the user's requested response format."}
	conv, err := driver.Start(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = conv.Close()
		stop, end := context.WithTimeout(context.Background(), 10*time.Second)
		defer end()
		if err := persistenthost.Shutdown(stop, root, "compact-live"); err != nil {
			t.Error(err)
		}
	}()
	if !conv.Capabilities().Has(ports.ChatCapabilityCompaction) {
		raw, _ := os.ReadFile(filepath.Join(root, "chat-hosts", "compact-live", "adapter.log"))
		t.Fatalf("native bridge did not advertise compaction: %s", raw)
	}
	await := func(wantCompact bool) string {
		t.Helper()
		var reply strings.Builder
		compacted := false
		for {
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
				return ""
			case ev, ok := <-conv.Events():
				if !ok {
					t.Fatal("provider stream closed")
				}
				if ev.ProviderEventID != "" {
					if err := conv.(ports.ChatProviderEventAcknowledger).AcknowledgeProviderEvent(ctx, ev.ProviderEventID); err != nil {
						t.Fatal(err)
					}
				}
				switch ev.Kind {
				case ports.ChatEventMessageDelta:
					reply.WriteString(ev.Delta)
				case ports.ChatEventMessageCompleted:
					reply.WriteString(ev.Text)
				case ports.ChatEventCompacted:
					compacted = true
					var counts struct {
						Before int64 `json:"tokensBefore"`
						After  int64 `json:"tokensAfter"`
					}
					if err := json.Unmarshal(ev.Detail, &counts); err != nil {
						t.Fatal(err)
					}
					if counts.Before <= counts.After || counts.After <= 0 {
						t.Fatalf("no measured reduction: %s", ev.Detail)
					}
					t.Logf("native compaction reduced context: %d -> %d tokens", counts.Before, counts.After)
				case ports.ChatEventError:
					t.Logf("provider error: %v", ev.Err)
				case ports.ChatEventTurnCompleted:
					if ev.TurnState != domain.TurnStateCompleted {
						t.Fatalf("turn failed: %+v", ev)
					}
					if compacted != wantCompact {
						t.Fatalf("compaction event=%v, want %v", compacted, wantCompact)
					}
					return reply.String()
				}
			}
		}
	}
	send := func(text string) string {
		t.Helper()
		ref, err := conv.SendTurn(ctx, ports.ChatUserMessage{Text: text, Origin: domain.MessageOriginHuman, Settings: ports.ChatTurnSettings{Model: model, Effort: "low"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := conv.(ports.ChatDeferredTurnStarter).StartDeferredTurn(ref.ProviderTurnID); err != nil {
			t.Fatal(err)
		}
		return await(false)
	}
	marker := "CEDAR-4821"
	send("Remember the verification marker " + marker + " for a later question. The following repetitive historical log can be summarized as all checks passed. Reply with ACK only.\n" + strings.Repeat("Archive check: all expected records match, no outstanding errors or pending changes.\n", 800))
	if _, err := conv.(ports.ChatCompactor).Compact(ctx); err != nil {
		t.Fatal(err)
	}
	await(true)
	nativeID := conv.ProviderConversationID()
	snapshot, err := plugin.ReadNativeSession(ctx, nativeID, root, root, env)
	if err != nil {
		t.Fatal(err)
	}
	summaries := 0
	for _, event := range snapshot.Events {
		if event.Type == "compaction/summary" {
			var facts struct {
				Model    string `json:"model"`
				Provider string `json:"provider"`
			}
			if err := json.Unmarshal(event.Data, &facts); err != nil {
				t.Fatal(err)
			}
			if facts.Model != selected || facts.Provider != "verification" {
				t.Fatalf("unexpected summarizer route: %+v", facts)
			}
			summaries++
		}
	}
	if summaries != 1 {
		t.Fatalf("durable summaries=%d, want 1", summaries)
	}
	if err := conv.Close(); err != nil {
		t.Fatal(err)
	}
	if err := persistenthost.Shutdown(ctx, root, "compact-live"); err != nil {
		t.Fatal(err)
	}
	conv, err = driver.Resume(ctx, ports.ChatResumeConfig{SessionID: start.SessionID, ProviderConversationID: nativeID, DataDir: root, WorkspacePath: root, Env: env, Model: model, Effort: "low", SystemPrompt: start.SystemPrompt})
	if err != nil {
		t.Fatal(err)
	}
	if !conv.Capabilities().Has(ports.ChatCapabilityCompaction) {
		t.Fatal("resumed session lost compaction capability")
	}
	reply := send("What was the verification marker? Reply with only the marker; do not call tools.")
	if !strings.Contains(reply, marker) {
		t.Fatalf("compacted cold-resume lost marker: %q", reply)
	}
	t.Log(fmt.Sprintf("verified %s summary, durable native history, cold resume and remembered marker", selected))
}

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
func TestLiveDSHInstructionCompaction(t *testing.T) {
	for _, automatic := range []bool{false, true} {
		t.Run(fmt.Sprintf("automatic=%v", automatic), func(t *testing.T) { testLiveDSHInstructionCompaction(t, automatic) })
	}
}

const dshFlashModel = "deepseek-v4.1-flash"

func flashTestEnv(t *testing.T, root, url, key string, automatic bool) map[string]string {
	t.Helper()
	home := filepath.Join(root, "dsh")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	patch := []map[string]any{
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{"verification": map[string]any{
			"api": "openai-completions", "apiKeyEnv": "LITELLM_API_KEY", "baseURL": url,
			"compat": map[string]any{"thinkingFormat": "openai", "supportsReasoningEffort": true, "supportsDeveloperRole": false},
			"models": []map[string]any{{"id": dshFlashModel, "contextWindow": 1047552, "maxTokens": 8192, "reasoningEfforts": map[string]string{"low": "low"}}},
		}}}},
		{"id": "acp", "config": map[string]any{"provider": "verification", "model": dshFlashModel}},
		{"id": "agent-default-model", "config": map[string]any{"provider": "verification", "model": dshFlashModel, "reasoningEffort": "low"}},
	}
	patch = append(patch, map[string]any{"id": "compaction-basic", "config": map[string]any{"auto": automatic, "thresholdRatio": 0.025, "headroomTokens": 4096, "retainTokens": 1000, "maxTokens": 4096}})
	raw, _ := json.Marshal(patch)
	if err := os.WriteFile(filepath.Join(home, "cordis.patch.yml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"DSH_HOME": home, "DSH_TELEMETRY_DISABLED": "1", "LITELLM_API_KEY": key, "AO_RUN_FILE": filepath.Join(root, "no-daemon")}
}

func testLiveDSHInstructionCompaction(t *testing.T, automatic bool) {
	if os.Getenv("AO_TEST_DSH_COMPACTION") != "1" {
		t.Skip("set AO_TEST_DSH_COMPACTION=1 and AO_DSH_COMPACTION_URL for real V4.1 Flash verification")
	}
	url := os.Getenv("AO_DSH_COMPACTION_URL")
	if url == "" || os.Getenv("LITELLM_API_KEY") == "" {
		t.Fatal("explicit gateway URL and LITELLM_API_KEY required")
	}
	root := t.TempDir()
	env := flashTestEnv(t, root, url, os.Getenv("LITELLM_API_KEY"), automatic)
	model := `["verification","deepseek-v4.1-flash"]`
	plugin := transferTestPlugin{deepseekharness.New()}
	driver := New(plugin, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	standing := "Do not call tools. Follow the user's requested response format.\nKeep this literal token: {{AO_LITERAL_4821}} 日本語."
	if file := os.Getenv("AO_DSH_INSTRUCTION_FIXTURE"); file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		standing = strings.TrimSpace(string(raw))
	}
	start := ports.ChatStartConfig{SessionID: "compact-live", DataDir: root, WorkspacePath: root, Env: env, Model: model, Effort: "low", SystemPrompt: standing}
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
					if !automatic && compacted != wantCompact {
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
	check := func(wantSummaries int) {
		t.Helper()
		snapshot, err := plugin.ReadNativeSession(ctx, conv.ProviderConversationID(), root, root, env)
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
				if facts.Model != dshFlashModel || facts.Provider != "verification" {
					t.Fatalf("unexpected summarizer route: %+v", facts)
				}
				summaries++
			}
		}
		if summaries < wantSummaries {
			t.Fatalf("durable summaries=%d, want at least %d", summaries, wantSummaries)
		}
		found := 0
		for _, raw := range snapshot.Projection.Messages {
			var m struct {
				Role    string `json:"role"`
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
			}
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			for _, part := range m.Content {
				if strings.Contains(part.Text, standing) {
					if m.Role != "system" {
						t.Fatal("standing instructions stored in compactable conversation history")
					}
					found += strings.Count(part.Text, standing)
				}
			}
		}
		if found != 1 {
			t.Fatalf("exact native system instructions occurrences=%d, want 1", found)
		}
		t.Logf("verified entire %d-byte instruction fixture intact in system role; durable summaries=%d", len(standing), summaries)
	}
	for cycle := 1; cycle <= 2; cycle++ {
		send("Remember the verification marker " + marker + " for a later question. The following repetitive historical log can be summarized as all checks passed. Reply with ACK only.\n" + strings.Repeat("Archive check: all expected records match, no outstanding errors or pending changes.\n", 1800))
		if !automatic {
			if _, err := conv.(ports.ChatCompactor).Compact(ctx); err != nil {
				t.Fatal(err)
			}
			await(true)
		}
		// A real inference turn forces native system-prompt reconstruction after
		// compaction; exact projection checks avoid relying on model recollection.
		// Keep a recent tail larger than retainTokens so the old log is eligible.
		send("Reply ACK only; do not call tools.\n" + strings.Repeat("Recent verification: all current checks passed and no new work is pending.\n", 150))
		// Automatic pressure checks precede admission of new input, so advance
		// again after the recent tail has entered the committed history.
		send("Reply ACK only; do not call tools.")
		check(cycle)
	}
	nativeID := conv.ProviderConversationID()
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
	check(2)
	t.Log(fmt.Sprintf("verified %s summary, durable native history, cold resume and remembered marker", dshFlashModel))
}

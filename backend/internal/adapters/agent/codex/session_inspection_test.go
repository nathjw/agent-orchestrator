package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestCodexMissingRolloutAllowsRecordedConversationFallback(t *testing.T) {
	p := &Plugin{}
	out, err := p.ReadNativeInspectionContext(t.Context(), ports.NativeInspectionRequest{
		NativeSessionRef: ports.NativeSessionRef{NativeSessionID: "missing", ConfigDir: t.TempDir()},
	})
	if err != nil || out.Source != "unavailable" {
		t.Fatalf("missing rollout masked AO history: %+v %v", out, err)
	}
}

func TestCodexInspectionRetainsInstructionsDefinitionsThinkingAndToolAttribution(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	body := `{"type":"session_meta","timestamp":"2026-11-25T00:00:00Z","payload":{"id":"native","cwd":"/repo","base_instructions":{"text":"System rules"}}}
{"type":"event_msg","timestamp":"2026-11-25T00:00:01Z","payload":{"type":"task_started","turn_id":"turn"}}
{"type":"response_item","timestamp":"2026-11-25T00:00:01Z","payload":{"type":"additional_tools","role":"developer","tools":[{"type":"function","name":"exec","parameters":{"type":"object"}}]}}
{"type":"response_item","timestamp":"2026-11-25T00:00:01Z","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"Developer rules"}]}}
{"type":"response_item","timestamp":"2026-11-25T00:00:01Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>cwd /repo</environment_context>"}]}}
{"type":"response_item","timestamp":"2026-11-25T00:00:02Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Review"}]}}
{"type":"response_item","timestamp":"2026-11-25T00:00:03Z","payload":{"type":"reasoning","summary":[{"type":"summary_text","text":"Check status"}],"encrypted_content":"ciphertext"}}
{"type":"response_item","timestamp":"2026-11-25T00:00:04Z","payload":{"type":"custom_tool_call","call_id":"c","name":"exec","input":"git status"}}
{"type":"response_item","timestamp":"2026-11-25T00:00:05Z","payload":{"type":"custom_tool_call_output","call_id":"c","output":"clean"}}
{"type":"response_item","timestamp":"2026-11-25T00:00:06Z","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Done"}]}}
{"type":"event_msg","timestamp":"2026-11-25T00:00:07Z","payload":{"type":"task_complete","turn_id":"turn"}}`
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := readCodexInspection(t.Context(), path, "native", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, item := range out.Items {
		kinds[item.Kind]++
		if !json.Valid(item.Raw) {
			t.Fatal("missing valid raw record", item.ID)
		}
		if item.Kind == "tool_result" && (item.Role != "tool" || item.ParentID != "native:c" || item.Text != "clean") {
			t.Fatal("tool result attribution", item)
		}
	}
	for _, kind := range []string{"system_prompt", "instructions", "tool_definition", "runtime_context", "user_request", "assistant_response", "thinking", "tool_call", "tool_result"} {
		if kinds[kind] != 1 {
			t.Fatal("missing or repeated native item", kind, kinds)
		}
	}
	encoded, _ := json.Marshal(out)
	if !strings.Contains(string(encoded), "Check status") {
		t.Fatal("thinking omitted")
	}
	if _, err := readCodexInspection(t.Context(), path, "other", "/repo"); err == nil {
		t.Fatal("accepted foreign native identity")
	}
	if _, err := readCodexInspection(t.Context(), path, "native", "/other"); err == nil {
		t.Fatal("accepted unrelated workspace")
	}
}

func TestCodexInspectionNativeIntegration(t *testing.T) {
	path, id, cwd := os.Getenv("AO_INSPECT_NATIVE_FILE"), os.Getenv("AO_INSPECT_NATIVE_ID"), os.Getenv("AO_INSPECT_NATIVE_CWD")
	if path == "" {
		t.Skip("explicit ASB native fixture required")
	}
	out, err := readCodexInspection(t.Context(), path, id, cwd)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, i := range out.Items {
		kinds[i.Kind]++
	}
	for _, kind := range []string{"system_prompt", "tool_definition", "user_request", "assistant_response", "tool_call", "tool_result"} {
		if kinds[kind] == 0 {
			t.Fatal("missing native item", kind)
		}
	}
	t.Logf("native Codex kinds: %v", kinds)
}

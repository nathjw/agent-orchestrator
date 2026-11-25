package claudecode

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestNativeTimelineSeparatesToolInputResultAndRetainsThinking(t *testing.T) {
	path := writeContextTrace(t,
		map[string]any{"type": "user", "uuid": "request", "timestamp": "2026-11-25T00:00:00Z", "message": map[string]any{"role": "user", "content": "Review"}},
		map[string]any{"type": "assistant", "uuid": "a", "timestamp": "2026-11-25T00:00:01Z", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "thinking", "thinking": "private"}, map[string]any{"type": "tool_use", "id": "tool", "name": "Agent", "input": map[string]any{"prompt": "Check this"}}}}},
		map[string]any{"type": "user", "uuid": "result", "timestamp": "2026-11-25T00:00:05Z", "toolUseResult": map[string]any{"agentId": "child-id"}, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tool", "content": []any{map[string]any{"type": "text", "text": "Review report"}, map[string]any{"type": "thinking", "thinking": "private result"}}}}}},
		map[string]any{"type": "assistant", "uuid": "done", "timestamp": "2026-11-25T00:00:06Z", "message": map[string]any{"role": "assistant", "stop_reason": "end_turn", "content": []any{map[string]any{"type": "text", "text": "Complete"}}}},
	)
	out, children, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil || len(out.Items) != 6 || len(children) != 1 || children[0].parentID != "native:tool" {
		t.Fatalf("native spans: %+v %+v %v", out, children, err)
	}
	tool := out.Items[3]
	if tool.Kind != "subagent" || tool.EndedAt == nil || tool.EndedAt.Sub(tool.StartedAt).Seconds() != 4 || !strings.Contains(tool.Text, "Check this") {
		t.Fatal("tool interval/result", tool)
	}
	if out.Items[4].Kind != "tool_result" || out.Items[4].Role != "tool" || out.Items[4].ParentID != tool.ID || !strings.Contains(out.Items[4].Text, "Review report") {
		t.Fatal("result lost its call attribution")
	}
	encoded, _ := json.Marshal(out)
	if !strings.Contains(string(encoded), "private") || !strings.Contains(string(encoded), "thinking") {
		t.Fatal("thinking missing from native timeline")
	}
}
func TestNativeTimelineDoesNotLoseStringToolResultMetadata(t *testing.T) {
	path := writeContextTrace(t, map[string]any{"type": "user", "uuid": "u", "timestamp": "2026-11-25T00:00:00Z", "toolUseResult": "native string", "message": map[string]any{"role": "user", "content": "Text"}})
	out, _, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil || len(out.Items) != 2 {
		t.Fatal("string metadata rejected whole message", out, err)
	}
}

func TestClaudeTimelineNativeIntegration(t *testing.T) {
	path, id := os.Getenv("AO_INSPECT_NATIVE_FILE"), os.Getenv("AO_INSPECT_NATIVE_ID")
	if path == "" {
		t.Skip("explicit ASB native fixture required")
	}
	out, _, err := readClaudeTimeline(t.Context(), path, id, "native:")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, i := range out.Items {
		kinds[i.Kind]++
	}
	for _, kind := range []string{"system_prompt", "tool_definition", "model_request", "assistant_response", "thinking", "tool_call", "tool_result"} {
		if kinds[kind] == 0 {
			t.Fatal("missing native item", kind)
		}
	}
	t.Logf("native Claude kinds: %v", kinds)
}

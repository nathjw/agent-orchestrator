package claudecode

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNativeTimelineUsesRealToolIntervalsAndOmitsThinking(t *testing.T) {
	path := writeContextTrace(t,
		map[string]any{"type": "user", "uuid": "request", "timestamp": "2026-11-25T00:00:00Z", "message": map[string]any{"role": "user", "content": "Review"}},
		map[string]any{"type": "assistant", "uuid": "a", "timestamp": "2026-11-25T00:00:01Z", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "thinking", "thinking": "private"}, map[string]any{"type": "tool_use", "id": "tool", "name": "Agent", "input": map[string]any{"prompt": "Check this"}}}}},
		map[string]any{"type": "user", "uuid": "result", "timestamp": "2026-11-25T00:00:05Z", "toolUseResult": map[string]any{"agentId": "child-id"}, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "tool", "content": []any{map[string]any{"type": "text", "text": "Review report"}, map[string]any{"type": "thinking", "thinking": "private result"}}}}}},
		map[string]any{"type": "assistant", "uuid": "done", "timestamp": "2026-11-25T00:00:06Z", "message": map[string]any{"role": "assistant", "stop_reason": "end_turn", "content": []any{map[string]any{"type": "text", "text": "Complete"}}}},
	)
	out, children, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil || len(out.Items) != 3 || len(children) != 1 || children[0].parentID != "native:tool" {
		t.Fatalf("native spans: %+v %+v %v", out, children, err)
	}
	tool := out.Items[1]
	if tool.Kind != "subagent" || tool.EndedAt == nil || tool.EndedAt.Sub(tool.StartedAt).Seconds() != 4 || tool.Text != "Review report" {
		t.Fatal("tool interval/result", tool)
	}
	encoded, _ := json.Marshal(out)
	if strings.Contains(string(encoded), "private") || strings.Contains(string(encoded), "thinking") {
		t.Fatal("thinking escaped native timeline")
	}
}
func TestNativeTimelineDoesNotLoseStringToolResultMetadata(t *testing.T) {
	path := writeContextTrace(t, map[string]any{"type": "user", "uuid": "u", "timestamp": "2026-11-25T00:00:00Z", "toolUseResult": "native string", "message": map[string]any{"role": "user", "content": "Text"}})
	out, _, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil || len(out.Items) != 1 {
		t.Fatal("string metadata rejected whole message", out, err)
	}
}

package claudecode

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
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

func TestClaudeTimelineOnlyRepeatsChangedRequestContext(t *testing.T) {
	read := map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object"}}
	edit := map[string]any{"name": "Edit", "input_schema": map[string]any{"type": "object"}}
	changedRead := map[string]any{"name": "Read", "description": "Updated schema", "input_schema": map[string]any{"type": "object"}}
	steps := []struct {
		source string
		system string
		tools  []map[string]any
	}{
		{"sdk", "Rules", []map[string]any{read, edit}},
		{"repl_main_thread", "Rules", []map[string]any{edit, read}}, // reordered, new shape hash
		{"conversation_title", "Title rules", []map[string]any{read}},
		{"", "Rules", []map[string]any{read, edit}}, // auxiliary request did not replace main context
		{"sdk", "New rules", []map[string]any{changedRead, edit}},
		{"sdk", "New rules", []map[string]any{changedRead}},
		{"sdk", "Rules", []map[string]any{read, edit}}, // restored system/schema and reintroduced Edit
	}
	records := []map[string]any{}
	for i, step := range steps {
		records = append(records,
			map[string]any{"type": "api-request-shape", "shapeHash": fmt.Sprint(i), "shape": map[string]any{"system": step.system, "tools": step.tools}},
			map[string]any{"type": "api-request", "id": fmt.Sprint(i), "querySource": step.source, "shapeHash": fmt.Sprint(i), "timestamp": time.Date(2026, 11, 25, 0, 0, i, 0, time.UTC).Format(time.RFC3339)},
		)
	}
	path := writeContextTrace(t, records...)
	out, _, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	requests := 0
	for _, item := range out.Items {
		if item.Kind == "model_request" {
			requests++
			if !json.Valid(item.Raw) || item.RawSource != "native" {
				t.Fatalf("request lost native raw data: %+v", item)
			}
			continue
		}
		got = append(got, item.ParentID+"/"+item.Title)
		if item.RawSource != "native" || !json.Valid(item.Raw) || item.Text == "" {
			t.Fatalf("changed context lost parsed/raw content: %+v", item)
		}
		if item.ParentID == "native:model:4" && item.Kind == "tool_definition" {
			want, _ := json.Marshal(changedRead)
			if string(item.Raw) != string(want) {
				t.Fatalf("changed schema raw = %s, want %s", item.Raw, want)
			}
		}
	}
	want := []string{
		"native:model:0/System prompt", "native:model:0/Read", "native:model:0/Edit",
		"native:model:2/System prompt", "native:model:2/Read",
		"native:model:4/System prompt", "native:model:4/Read",
		"native:model:6/System prompt", "native:model:6/Read", "native:model:6/Edit",
	}
	if !reflect.DeepEqual(got, want) || requests != len(steps) || len(out.Warnings) != 0 {
		t.Fatalf("context rows = %v, want %v; requests = %d, warnings = %v", got, want, requests, out.Warnings)
	}
}

func TestClaudeTimelineRepeatedCatalogDoesNotExhaustHistory(t *testing.T) {
	tools := []map[string]any{}
	for i := range 32 {
		tools = append(tools, map[string]any{"name": fmt.Sprintf("Tool%d", i), "description": strings.Repeat("schema ", 150), "input_schema": map[string]any{"type": "object"}})
	}
	records := []map[string]any{
		{"type": "api-request-shape", "shapeHash": "shape", "shape": map[string]any{"system": "Rules", "tools": tools}},
		{"type": "user", "uuid": "ask", "timestamp": "2026-11-25T00:00:00Z", "message": map[string]any{"role": "user", "content": "hi"}},
	}
	for i := range 80 {
		if i == 40 {
			records = append(records, map[string]any{"type": "user", "uuid": "follow-up", "timestamp": "2026-11-25T00:00:40Z", "message": map[string]any{"role": "user", "content": "Continue"}})
		}
		records = append(records, map[string]any{"type": "api-request", "id": fmt.Sprint(i), "querySource": "sdk", "shapeHash": "shape", "timestamp": time.Date(2026, 11, 25, 0, 0, i+1, 0, time.UTC).Format(time.RFC3339)})
	}
	records = append(records, map[string]any{"type": "assistant", "uuid": "done", "requestRef": "79", "timestamp": "2026-11-25T00:02:00Z", "message": map[string]any{"role": "assistant", "stop_reason": "end_turn", "content": "Final response"}})
	path := writeContextTrace(t, records...)
	out, _, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, item := range out.Items {
		kinds[item.Kind]++
		if item.Kind == "assistant_response" && (item.Text != "Final response" || item.ParentID != "native:model:79") {
			t.Fatalf("final response lost content/ownership: %+v", item)
		}
	}
	if kinds["system_prompt"] != 1 || kinds["tool_definition"] != len(tools) || kinds["model_request"] != 80 || kinds["request"] != 2 || kinds["assistant_response"] != 1 || len(out.Warnings) != 0 {
		t.Fatalf("repeated setup consumed history budget: kinds = %v, warnings = %v", kinds, out.Warnings)
	}
}

func TestClaudeTimelineToolResultsAfterDisplayLimit(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
		text  string
	}{
		{"items", 2000, "response"},
		{"content", 70, strings.Repeat("x", 64<<10)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := []map[string]any{
				{"type": "assistant", "uuid": "retained", "timestamp": "2026-11-25T00:00:00Z", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "retained", "name": "Read", "input": map[string]any{}}}}},
			}
			for i := range tc.count {
				records = append(records, map[string]any{"type": "assistant", "uuid": fmt.Sprint(i), "timestamp": "2026-11-25T00:00:01Z", "message": map[string]any{"role": "assistant", "content": tc.text}})
			}
			records = append(records,
				map[string]any{"type": "assistant", "uuid": "omitted", "timestamp": "2026-11-25T00:00:02Z", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "omitted", "name": "Agent", "input": map[string]any{}}}}},
				map[string]any{"type": "user", "uuid": "omitted-result", "timestamp": "2026-11-25T00:00:03Z", "toolUseResult": map[string]any{"agentId": "omitted-child"}, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "omitted", "content": "Done"}}}},
				map[string]any{"type": "user", "uuid": "retained-result", "timestamp": "2026-11-25T00:00:04Z", "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": "retained", "content": "Done"}}}},
			)
			out, children, err := readClaudeTimeline(t.Context(), writeContextTrace(t, records...), "native", "native:")
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Items) == 0 || len(out.Items) > 2000 || len(out.Warnings) == 0 || len(children) != 0 {
				t.Fatalf("items = %d, warnings = %v, children = %v", len(out.Items), out.Warnings, children)
			}
			if tc.name == "content" && len(out.Items) >= 2000 {
				t.Fatal("expected content limit before item limit")
			}
			tool := out.Items[0]
			if tool.ID != "native:retained" || tool.Status != "completed" || tool.EndedAt == nil || tool.EndedAt.Sub(tool.StartedAt) != 4*time.Second {
				t.Fatalf("retained tool lost completion: %+v", tool)
			}
			for _, item := range out.Items {
				if item.ID == "native:omitted" {
					t.Fatal("tool beyond display limit was retained")
				}
			}
		})
	}
}

func TestClaudeTimelineUnansweredToolWithIncompleteTail(t *testing.T) {
	path := writeContextTrace(t,
		map[string]any{"type": "assistant", "uuid": "pending", "timestamp": "2026-11-25T00:00:00Z", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "id": "pending", "name": "Read", "input": map[string]any{}}}}},
		map[string]any{"type": "last-prompt", "timestamp": "2026-11-25T00:00:01Z"},
	)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := f.WriteString(`{"type":"user","sessionId":"native","message":`)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		t.Fatalf("append tail: %v; close: %v", writeErr, closeErr)
	}
	out, _, err := readClaudeTimeline(t.Context(), path, "native", "native:")
	if err != nil || len(out.Items) != 1 {
		t.Fatalf("items = %d, err = %v", len(out.Items), err)
	}
	if item := out.Items[0]; item.ID != "native:pending" || item.Status != "running" || item.EndedAt != nil {
		t.Fatalf("unanswered tool lost pending state: %+v", item)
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

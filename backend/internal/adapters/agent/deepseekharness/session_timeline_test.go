package deepseekharness

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDSHTimelineRecordsContextOnlyAtNativeEvents(t *testing.T) {
	events := []NativeSessionEvent{
		{Type: "turn/start", Data: json.RawMessage(`{"turn":1}`)},
		{Type: "step/start", Data: json.RawMessage(`{"turn":1,"step":1}`)},
		{Type: "system/message", Data: json.RawMessage(`{"message":{"role":"system","content":"Original rules"}}`)},
		{Type: "request/header", Data: json.RawMessage(`{"header":{"tools":[{"name":"read","description":"Original tool"}]}}`)},
		{Type: "user/message", Data: json.RawMessage(`{"content":"Inspect the file"}`)},
		{Type: "tool/call", Data: json.RawMessage(`{"callId":"read-1","name":"read","arguments":"{\"path\":\"README.md\"}"}`)},
		{Type: "tool/result", Data: json.RawMessage(`{"message":{"toolCallId":"read-1","content":"File contents"}}`)},
		{Type: "step/end", Data: json.RawMessage(`{}`)},
		{Type: "step/start", Data: json.RawMessage(`{"turn":1,"step":2}`)},
		{Type: "assistant/message", Data: json.RawMessage(`{"message":{"content":"Inspected"}}`)},
		{Type: "step/end", Data: json.RawMessage(`{}`)},
		{Type: "turn/end", Data: json.RawMessage(`{}`)},
		{Type: "turn/start", Data: json.RawMessage(`{"turn":2}`)},
		{Type: "step/start", Data: json.RawMessage(`{"turn":2,"step":1}`)},
		{Type: "system/message", Data: json.RawMessage(`{"message":{"role":"system","content":"Updated rules"}}`)},
		{Type: "request/header", Data: json.RawMessage(`{"header":{"tools":[{"name":"read","description":"Updated tool"}]}}`)},
		{Type: "request/header", Data: json.RawMessage(`{"header":{"tools":[{"name":"read","description":"Updated again"}]}}`)},
		{Type: "step/end", Data: json.RawMessage(`{}`)},
		{Type: "step/start", Data: json.RawMessage(`{"turn":2,"step":2}`)},
	}
	for i := range events {
		events[i].Seq = i + 1
		events[i].Time = 1795564800000 + int64(i)*1000
	}
	out := dshTimeline(NativeSessionSnapshot{Events: events})
	counts := map[string]int{}
	ids := map[string]bool{}
	var prompts, definitions []string
	for _, item := range out.Items {
		if ids[item.ID] {
			t.Fatalf("duplicate timeline ID: %s", item.ID)
		}
		ids[item.ID] = true
		counts[item.Kind]++
		switch item.Kind {
		case "system_prompt", "tool_definition", "request_settings":
			if item.ParentID != "native:dsh:2" && item.ParentID != "native:dsh:14" {
				t.Fatalf("context replayed without a native event: %+v", item)
			}
			if item.Kind == "system_prompt" {
				prompts = append(prompts, item.Text)
			}
			if item.Kind == "tool_definition" {
				definitions = append(definitions, item.Text)
			}
			if len(item.Raw) == 0 || item.RawSource != "native" {
				t.Fatalf("lost recorded context: %+v", item)
			}
		case "tool_call":
			if item.ParentID != "native:dsh:2" || item.EndedAt == nil || !item.EndedAt.Equal(time.UnixMilli(events[6].Time)) {
				t.Fatalf("lost actual tool span: %+v", item)
			}
		case "tool_result":
			if item.ParentID != "native:read-1" || item.Text != "File contents" {
				t.Fatalf("lost actual tool result: %+v", item)
			}
		}
	}
	for kind, want := range map[string]int{"request": 2, "model_request": 4, "system_prompt": 2, "request_settings": 3, "tool_definition": 3, "user_request": 1, "tool_call": 1, "tool_result": 1, "assistant_response": 1} {
		if counts[kind] != want {
			t.Errorf("%s count = %d, want %d", kind, counts[kind], want)
		}
	}
	if strings.Join(prompts, "|") != "Original rules|Updated rules" {
		t.Fatalf("lost prompt changes: %v", prompts)
	}
	for i, want := range []string{"Original tool", "Updated tool", "Updated again"} {
		if i >= len(definitions) || !strings.Contains(definitions[i], want) {
			t.Fatalf("lost tool schema changes: %v", definitions)
		}
	}
}

func TestDSHTimelineRepeatedStepsDoNotExhaustContextBudget(t *testing.T) {
	var snapshot NativeSessionSnapshot
	add := func(kind, data string) {
		n := len(snapshot.Events) + 1
		snapshot.Events = append(snapshot.Events, NativeSessionEvent{Seq: n, Time: 1795564800000 + int64(n)*1000, Type: kind, Data: json.RawMessage(data)})
	}
	add("turn/start", `{"turn":1}`)
	add("step/start", `{"step":1}`)
	add("system/message", `{"message":{"role":"system","content":"Standing instructions"}}`)
	var definitions []string
	for i := range 30 {
		definitions = append(definitions, fmt.Sprintf(`{"name":"tool-%d"}`, i))
	}
	add("request/header", `{"header":{"tools":[`+strings.Join(definitions, ",")+`]}}`)
	add("step/end", `{}`)
	for step := 2; step <= 80; step++ {
		add("step/start", fmt.Sprintf(`{"step":%d}`, step))
		add("step/end", `{}`)
	}
	add("assistant/message", `{"message":{"content":"Final response"}}`)
	add("turn/end", `{}`)
	out := dshTimeline(snapshot)
	// One turn, 80 steps, one prompt, one header, 30 tools and one response.
	if len(out.Items) != 114 || len(out.Warnings) != 0 || out.Items[len(out.Items)-1].Text != "Final response" {
		t.Fatalf("repeated context displaced real activity: items=%d warnings=%v", len(out.Items), out.Warnings)
	}
}

func TestDSHTimelineCanInspectUnsettledHistoryWithBoundedToolResults(t *testing.T) {
	out := dshTimeline(NativeSessionSnapshot{Events: []NativeSessionEvent{
		{Type: "turn/start", Seq: 1, Time: 1795564800000, Data: json.RawMessage(`{"turn":1}`)},
		{Type: "user/message", Seq: 2, Time: 1795564800001, Data: json.RawMessage(`{"content":[{"type":"text","text":"Review"}]}`)},
		{Type: "tool/call", Seq: 3, Time: 1795564801000, Data: json.RawMessage(`{"callId":"t","name":"shell","arguments":"{\"command\":\"git status\"}"}`)},
		{Type: "tool/result", Seq: 4, Time: 1795564805000, Data: json.RawMessage(`{"message":{"toolCallId":"t","content":[{"type":"text","text":"clean"}]}}`)},
		{Type: "assistant/message", Seq: 5, Time: 1795564806000, Data: json.RawMessage(`{"message":{"content":[{"type":"reasoning","text":"secret"},{"type":"text","text":"Done"}]}}`)},
	}})
	if len(out.Items) != 6 || out.Items[0].EndedAt != nil || out.Items[2].EndedAt == nil || out.Items[3].Text != "clean" || out.Items[3].ParentID != out.Items[2].ID || out.Items[5].Kind != "assistant_response" {
		t.Fatalf("unsettled read: %+v", out)
	}
	encoded, _ := json.Marshal(out)
	if !strings.Contains(string(encoded), "secret") {
		t.Fatal("thinking missing")
	}
}

func TestDSHContextIncludesNativeSystemToolsAndInjectedInstructions(t *testing.T) {
	snapshot := NativeSessionSnapshot{}
	if err := json.Unmarshal([]byte(`{"projection":{"header":{"tools":[{"name":"Read","description":"Read a file","parameters":{"type":"object"}}]},"messages":[{"role":"system","content":[{"type":"text","text":"System rules"}]},{"role":"user","source":{"kind":"agent-instructions"},"content":[{"type":"text","text":"AGENTS instructions"}]},{"role":"user","source":{"kind":"runtime-context"},"content":[{"type":"text","text":"Runtime facts"}]},{"role":"assistant","content":[{"type":"reasoning","text":"Think first"},{"type":"text","text":"Response"}]}]}}`), &snapshot); err != nil {
		t.Fatal(err)
	}
	out := dshContext(snapshot)
	kinds := map[string]bool{}
	for _, s := range out.Sources {
		kinds[s.Kind] = true
		if s.Kind == "instructions" && (s.Role != "developer" || s.NativeRole != "user") {
			t.Fatal("misclassified injected user-role message")
		}
	}
	for _, kind := range []string{"system_prompt", "tool_definition", "instructions", "runtime_context", "thinking", "assistant_response"} {
		if !kinds[kind] {
			t.Fatal("missing native context", kind)
		}
	}
}

func TestDSHInspectionNativeIntegration(t *testing.T) {
	path := os.Getenv("AO_INSPECT_NATIVE_FILE")
	if path == "" {
		t.Skip("explicit ASB native fixture required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot NativeSessionSnapshot
	if err = json.Unmarshal(data, &snapshot); err != nil {
		t.Fatal(err)
	}
	context := dshContext(snapshot)
	kinds := map[string]int{}
	for _, s := range context.Sources {
		kinds[s.Kind]++
	}
	for _, kind := range []string{"system_prompt", "tool_definition", "instructions", "thinking", "assistant_response", "tool_call", "tool_result"} {
		if kinds[kind] == 0 {
			t.Fatal("missing native context", kind)
		}
	}
	timeline := dshTimeline(snapshot)
	timelineKinds := map[string]int{}
	for _, i := range timeline.Items {
		timelineKinds[i.Kind]++
	}
	if timelineKinds["model_request"] != 3 || timelineKinds["tool_definition"] < 27 || timelineKinds["system_prompt"] < 1 {
		t.Fatal("missing native step hierarchy")
	}
	t.Logf("native DSH context kinds: %v; timeline kinds: %v", kinds, timelineKinds)
}

func TestDSHTimelineDoesNotDropHeaderWithStringReason(t *testing.T) {
	out := dshTimeline(NativeSessionSnapshot{Events: []NativeSessionEvent{
		{Type: "turn/start", Seq: 1, Time: 1795564800000, Data: json.RawMessage(`{"turn":1}`)},
		{Type: "step/start", Seq: 2, Time: 1795564800001, Data: json.RawMessage(`{"turn":1,"step":1}`)},
		{Type: "request/header", Seq: 3, Time: 1795564800002, Data: json.RawMessage(`{"reason":"initial","header":{"tools":[{"name":"Read","parameters":{"type":"object"}}]}}`)},
	}})
	found := false
	for _, item := range out.Items {
		if item.Kind == "tool_definition" {
			found = true
			if item.Title != "Read" || item.ParentID == "" {
				t.Fatal("bad schema attribution")
			}
		}
	}
	if !found {
		t.Fatal("string reason discarded the saved request header")
	}
}

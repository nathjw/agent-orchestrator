package deepseekharness

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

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

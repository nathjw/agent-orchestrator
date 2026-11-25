package opencodev2

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestOpenCodeTimelineSeparatesToolsAndRetainsReasoning(t *testing.T) {
	var doc map[string]any
	err := json.Unmarshal([]byte(`{"messages":[{"type":"user","id":"u","text":"Review","time":{"created":1795564800000}},{"type":"assistant","id":"a","time":{"created":1795564801000,"completed":1795564809000},"content":[{"type":"reasoning","text":"secret thinking"},{"type":"tool","id":"tool","name":"bash","time":{"created":1795564802000,"completed":1795564806000},"state":{"status":"completed","input":{"command":"git status"},"content":[{"type":"text","text":"clean"}]}}]},{"type":"idle","id":"i","outcome":"success","time":{"created":1795564810000}}]}`), &doc)
	if err != nil {
		t.Fatal(err)
	}
	out := openCodeTimeline(doc)
	if len(out.Items) != 6 || out.Items[0].EndedAt == nil || out.Items[4].EndedAt.Sub(out.Items[4].StartedAt).Seconds() != 4 || out.Items[5].Text != "clean" || out.Items[5].ParentID != out.Items[4].ID {
		t.Fatalf("native spans: %+v", out)
	}
	data, _ := json.Marshal(out)
	if !strings.Contains(string(data), "secret") {
		t.Fatal("reasoning missing")
	}
}

func TestOpenCodeInspectionNativeIntegration(t *testing.T) {
	path := os.Getenv("AO_INSPECT_NATIVE_FILE")
	if path == "" {
		t.Skip("explicit ASB native fixture required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	out := openCodeTimeline(doc)
	kinds := map[string]int{}
	for _, i := range out.Items {
		kinds[i.Kind]++
	}
	for _, kind := range []string{"system_message", "thinking", "tool_call", "tool_result", "user_request", "assistant_response"} {
		if kinds[kind] == 0 {
			t.Fatal("missing native item", kind)
		}
	}
	t.Logf("native OpenCode kinds: %v", kinds)
}

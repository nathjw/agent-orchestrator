package opencodev2

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOpenCodeTimelineUsesNativeToolTimesAndExcludesReasoning(t *testing.T) {
	var doc map[string]any
	err := json.Unmarshal([]byte(`{"messages":[{"type":"user","id":"u","text":"Review","time":{"created":1795564800000}},{"type":"assistant","id":"a","time":{"created":1795564801000,"completed":1795564809000},"content":[{"type":"reasoning","text":"secret thinking"},{"type":"tool","id":"tool","name":"bash","time":{"created":1795564802000,"completed":1795564806000},"state":{"status":"completed","input":{"command":"git status"},"content":[{"type":"text","text":"clean"}]}}]},{"type":"idle","id":"i","outcome":"success","time":{"created":1795564810000}}]}`), &doc)
	if err != nil {
		t.Fatal(err)
	}
	out := openCodeTimeline(doc)
	if len(out.Items) != 2 || out.Items[0].EndedAt == nil || out.Items[1].EndedAt.Sub(out.Items[1].StartedAt).Seconds() != 4 || out.Items[1].Text != "clean" {
		t.Fatalf("native spans: %+v", out)
	}
	data, _ := json.Marshal(out)
	if strings.Contains(string(data), "secret") {
		t.Fatal("reasoning escaped")
	}
}

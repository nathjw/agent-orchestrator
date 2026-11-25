package deepseekharness

import (
	"encoding/json"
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
	if len(out.Items) != 4 || out.Items[0].EndedAt != nil || out.Items[2].EndedAt == nil || out.Items[2].Text != "clean" {
		t.Fatalf("unsettled read: %+v", out)
	}
	encoded, _ := json.Marshal(out)
	if strings.Contains(string(encoded), "secret") {
		t.Fatal("thinking escaped")
	}
}

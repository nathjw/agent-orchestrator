package deepseekharnessacp

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func nativeEvent(seq int, kind, data string) deepseekharness.NativeSessionEvent {
	return deepseekharness.NativeSessionEvent{Seq: seq, Type: kind, Data: json.RawMessage(data)}
}

func TestNativeHistoryPreservesOrderIdentityAndOnlyHumanInput(t *testing.T) {
	snapshot := deepseekharness.NativeSessionSnapshot{Events: []deepseekharness.NativeSessionEvent{
		nativeEvent(0, "turn/start", `{"turn":1}`),
		nativeEvent(1, "user/message", `{"id":"human-1","source":{"kind":"user"},"content":[{"type":"text","text":"request"}]}`),
		nativeEvent(2, "user/message", `{"id":"context-1","source":{"kind":"runtime-context"},"content":[{"type":"text","text":"private runtime reminder"}]}`),
		nativeEvent(3, "assistant/message", `{"message":{"id":"answer-1","content":[{"type":"reasoning","text":"considering"},{"type":"text","text":"answer"}]}}`),
		nativeEvent(4, "tool/call", `{"callId":"tool-1","name":"read_file","arguments":"{\"path\":\"a.go\"}"}`),
		nativeEvent(5, "tool/result", `{"message":{"toolCallId":"tool-1","content":[{"type":"text","text":"contents"}]}}`),
		nativeEvent(6, "turn/end", `{"turn":1,"reason":{"kind":"completed"}}`),
		nativeEvent(7, "request/header", `{"reason":"model-changed","source":"native"}`),
	}}
	got, err := nativeHistory("native-id", snapshot)
	if err != nil {
		t.Fatal(err)
	}
	want := []ports.ChatEventKind{ports.ChatEventTurnStarted, ports.ChatEventUserMessageCompleted, ports.ChatEventActivityCompleted, ports.ChatEventMessageCompleted, ports.ChatEventActivityStarted, ports.ChatEventActivityCompleted, ports.ChatEventTurnCompleted}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	ids := map[string]bool{}
	for i, e := range got {
		if e.Kind != want[i] || e.ProviderConversationID != "native-id" || e.ProviderTurnID != "dsh:native-id:turn:1" || e.ProviderEventID == "" || ids[e.ProviderEventID] {
			t.Fatal(i, e)
		}
		ids[e.ProviderEventID] = true
	}
	if got[1].Text != "request" || got[1].NativeUserMessageID != "human-1" || got[2].ActivityKind != domain.ActivityKindReasoning || got[2].Text != "considering" || got[3].Text != "answer" {
		t.Fatal(got)
	}
	again, err := nativeHistory("native-id", snapshot)
	if err != nil || len(got) != len(again) {
		t.Fatal("replay identities changed", err)
	}
	for i := range got {
		if got[i].ProviderEventID != again[i].ProviderEventID || got[i].ProviderItemID != again[i].ProviderItemID || got[i].Text != again[i].Text {
			t.Fatal("replay identities changed", i)
		}
	}
}

func TestNativeHistoryRejectsUnsettledAndUnrenderableUserHistory(t *testing.T) {
	_, err := nativeHistory("id", deepseekharness.NativeSessionSnapshot{Events: []deepseekharness.NativeSessionEvent{nativeEvent(0, "turn/start", `{"turn":1}`)}})
	if !errors.Is(err, ports.ErrChatHistoryUnsettled) {
		t.Fatal(err)
	}
	_, err = nativeHistory("id", deepseekharness.NativeSessionSnapshot{Events: []deepseekharness.NativeSessionEvent{nativeEvent(0, "user/message", `{"source":{"kind":"user"},"content":[{"type":"image"}]}`)}})
	if !errors.Is(err, ports.ErrChatHistoryUnavailable) {
		t.Fatal(err)
	}
}

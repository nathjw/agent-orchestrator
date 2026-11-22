package acp

import (
	"context"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestNativeHistoryUsesLiveItemScopeAndFreshProviderReads(t *testing.T) {
	reads := 0
	d := New(Config{NativeHistory: func(context.Context, LaunchConfig, string) ([]ports.ChatEvent, error) {
		reads++
		return []ports.ChatEvent{{Kind: ports.ChatEventMessageCompleted, ProviderItemID: "native-message", NativeUserMessageID: "raw-native-user"}}, nil
	}}, nil)
	native := &conversation{providerScopeID: "conversation:root"}
	wrapped := d.withNativeHistory(native, LaunchConfig{})
	reader, ok := wrapped.(ports.ChatHistoryRefresher)
	if !ok {
		t.Fatal("missing authoritative refresh")
	}
	for range 2 {
		events, err := reader.RefreshHistory(context.Background())
		if err != nil || len(events) != 1 {
			t.Fatal(events, err)
		}
		if events[0].ProviderItemID != native.providerItemID("native-message") || events[0].NativeUserMessageID != "raw-native-user" {
			t.Fatal("native replay lost live scope or native identity", events)
		}
	}
	if reads != 2 {
		t.Fatal("refresh returned cached evidence", reads)
	}
	if _, ok := wrapped.(ports.ChatProviderTerminator); !ok {
		t.Fatal("lost single-controller termination")
	}
	if _, ok := wrapped.(ports.ChatDeferredTurnStarter); !ok {
		t.Fatal("lost dispatch admission fence")
	}
	if !wrapped.Capabilities().Has(ports.ChatCapabilityHistory) {
		t.Fatal("native history not advertised")
	}
}

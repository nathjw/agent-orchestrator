package domain

import (
	"strings"
	"testing"
)

func TestMessageMetadataAbsentAndFutureValues(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", "not JSON"} {
		if ParseMessageMetadata(raw) != nil {
			t.Fatalf("invalid legacy metadata accepted: %s", raw)
		}
	}
	future := ParseMessageMetadata(`{"version":2,"sourceKind":"future_source","intent":"future_intent","emitter":{"kind":"daemon"}}`)
	if future == nil || future.Version != 2 || future.SourceKind != "future_source" || future.Intent != "future_intent" {
		t.Fatal(future)
	}
	if err := (MessagePurpose{Intent: "future_intent"}).Validate(); err == nil {
		t.Fatal("accepted unsupported authored intent")
	}
	if err := (MessagePurpose{Summary: strings.Repeat("a", 281)}).Validate(); err == nil {
		t.Fatal("accepted long summary")
	}
	if err := (MessagePurpose{Summary: strings.Repeat("é", 280)}).Validate(); err != nil {
		t.Fatal(err)
	}
}

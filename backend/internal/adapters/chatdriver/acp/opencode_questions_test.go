package acp

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestOpenCodeQuestionsAcceptRequiredOtherAndKeepProviderFieldNames(t *testing.T) {
	schema := map[string]any{
		"required": []any{"q0", "q1"},
		"properties": map[string]any{
			"q0":        map[string]any{"type": "string", "oneOf": []any{map[string]any{"const": "Go"}}},
			"q0_custom": map[string]any{"type": "string", "_meta": map[string]any{"retained": true}},
			"q1":        map[string]any{"type": "array", "items": map[string]any{"anyOf": []any{map[string]any{"const": "Linux"}}}},
			"q1_custom": map[string]any{"type": "string"},
		},
	}
	markOpenCodeCustomAnswers(schema)
	response := ports.ChatInputResponse{Action: ports.ChatInputActionAccept, Content: map[string]any{"q0_custom": "Rust", "q1_custom": "Other host"}}
	if err := validateInputResponse(ports.ChatInputRequest{Mode: ports.ChatInputModeForm, Schema: schema}, response); err != nil {
		t.Fatal(err)
	}
	result := acpInputResponse(response)
	if result.Accept == nil || result.Accept.Content["q0_custom"] != "Rust" || len(result.Accept.Content) != 2 {
		t.Fatalf("provider response = %+v", result)
	}
	properties := schema["properties"].(map[string]any)
	meta := properties["q0_custom"].(map[string]any)["_meta"].(map[string]any)
	if meta["retained"] != true {
		t.Fatal("provider metadata was replaced")
	}
	if err := validateInputResponse(ports.ChatInputRequest{Mode: ports.ChatInputModeForm, Schema: schema}, ports.ChatInputResponse{Action: ports.ChatInputActionAccept, Content: map[string]any{"q0_custom": " ", "q1_custom": "Other"}}); err == nil {
		t.Fatal("blank required answer was accepted")
	}
}

func TestOpenCodeQuestionMarkersDoNotPairUnrelatedOrNonChoiceFields(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{
		"name": map[string]any{"type": "string"}, "name_custom": map[string]any{"type": "string"},
		"q0": map[string]any{"type": "string"}, "q0_custom": map[string]any{"type": "string"},
		"q1_custom": map[string]any{"type": "string"},
	}}
	markOpenCodeCustomAnswers(schema)
	if got := formCustomAnswers(schema["properties"].(map[string]any)); len(got) != 0 {
		t.Fatalf("unrelated fields paired: %v", got)
	}
}

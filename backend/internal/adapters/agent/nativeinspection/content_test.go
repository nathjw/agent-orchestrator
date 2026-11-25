package nativeinspection

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMixedMessagePreservesNativeJSONAndSemanticToolRole(t *testing.T) {
	raw := json.RawMessage(`[{"type":"text","text":"Follow up"},{"type":"tool_result","tool_use_id":"call","content":[{"type":"text","text":"First"},{"type":"text","text":"Second"}]},{"type":"thinking","thinking":"Check the edge case"}]`)
	s := Sources("message", "user", raw)
	if len(s) != 3 || s[0].Kind != "user_request" || s[1].Kind != "tool_result" || s[1].Role != "tool" || s[1].NativeRole != "user" || s[1].Text != "First\n\nSecond" || s[2].Kind != "thinking" || s[2].Text != "Check the edge case" {
		t.Fatalf("mixed message classification: %+v", s)
	}
	if !strings.Contains(string(s[1].Raw), `"tool_use_id":"call"`) {
		t.Fatal("native tool correlation disappeared")
	}
}
func TestRequestSourcesCoverSystemSchemasCallsResultsAndThinking(t *testing.T) {
	s := RequestSources(json.RawMessage(`{"model":"test","messages":[{"role":"system","content":"Rules"},{"role":"user","content":"Review"},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare"}],"tool_calls":[{"id":"c","function":{"name":"Read","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c","content":"Result"}],"tools":[{"type":"function","function":{"name":"Read","parameters":{"type":"object"}}}]}`))
	kinds := map[string]bool{}
	for _, item := range s {
		kinds[item.Kind] = true
		if len(item.Raw) == 0 || !json.Valid(item.Raw) {
			t.Fatal("missing recorded JSON")
		}
	}
	for _, kind := range []string{"system_prompt", "tool_definition", "user_request", "thinking", "tool_call", "tool_result"} {
		if !kinds[kind] {
			t.Fatal("missing request component", kind)
		}
	}
}
func TestContentFormattingSeparatesParagraphsAndKeepsScriptInput(t *testing.T) {
	if got := ContentText(json.RawMessage(`[{"type":"text","text":"First"},{"type":"text","text":"Second"}]`)); got != "First\n\nSecond" {
		t.Fatal(got)
	}
	if got := ContentText(json.RawMessage(`{"type":"custom_tool_call","input":"git status"}`)); got != "git status" {
		t.Fatal(got)
	}
}

func TestRequestSourcesIncludeOpenAIReasoningContent(t *testing.T) {
	sources := RequestSources(json.RawMessage(`{"messages":[{"role":"assistant","content":"Answer","reasoning_content":"Recorded thought"}]}`))
	for _, s := range sources {
		if s.Kind == "thinking" && s.Text == "Recorded thought" && json.Valid(s.Raw) {
			return
		}
	}
	t.Fatal("OpenAI reasoning_content omitted")
}

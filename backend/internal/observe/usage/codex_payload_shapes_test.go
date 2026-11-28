package usage

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// Cumulative and per-event payloads must retain the same token facts.
func TestCodexPayloadShapesPreserveTokenFacts(t *testing.T) {
	const modelID = "gpt-5.6"
	// One logical event, 40 uncached input of which 10 are cache writes,
	// described the two ways Codex is allowed to describe it.
	last := codexTokenVector{
		InputTokens: 100, CachedInputTokens: 60, CacheWriteInputTokens: 10,
		OutputTokens: 20, ReasoningOutputTokens: 5, TotalTokens: 120,
	}
	shapes := map[string][]jsonlRecord{
		"cumulative only": {
			{Offset: 0, Data: []byte(`{"type":"session_meta","payload":{"model_provider":"openai"}}`)},
			{Offset: 100, Data: []byte(`{"type":"turn_context","payload":{"model":` + mustJSONString(modelID) + `}}`)},
			{Offset: 200, Data: codexTokenLine("2026-07-01T10:00:00Z", 100, 60, 10, 20, 5)},
		},
		"with last_token_usage": {
			{Offset: 0, Data: []byte(`{"type":"session_meta","payload":{"model_provider":"openai"}}`)},
			{Offset: 100, Data: []byte(`{"type":"turn_context","payload":{"model":` + mustJSONString(modelID) + `}}`)},
			{Offset: 200, Data: codexTokenLineWithLast("2026-07-01T10:00:00Z", last, last)},
		},
	}

	parsed := map[string]domain.ModelUsageEvent{}
	for name, records := range shapes {
		result := parseRecords(
			usageSource(domain.UsageSourceCodexRollout), records, 500, time.Unix(1700000000, 0).UTC(),
		)
		if len(result.Events) != 1 {
			t.Fatalf("%s: events = %d, want 1", name, len(result.Events))
		}
		event := result.Events[0]
		var usage struct {
			Derived int64 `json:"ao_derived_cache_write_input_tokens"`
			Last    struct {
				Write int64 `json:"cache_write_input_tokens"`
			} `json:"last_token_usage"`
		}
		if err := json.Unmarshal([]byte(event.ProviderUsageJSON), &usage); err != nil {
			t.Fatal(err)
		}
		write := usage.Last.Write
		if name == "cumulative only" {
			write = usage.Derived
		}
		if write != 10 {
			t.Fatalf("%s: cache-write tokens = %d, want 10", name, write)
		}
		// Raw provider evidence preserves its source shape; normalized facts match.
		event.ProviderUsageJSON = ""
		parsed[name] = event
	}
	if !reflect.DeepEqual(parsed["cumulative only"], parsed["with last_token_usage"]) {
		t.Fatalf("the same event parsed differently per payload shape:\n cumulative only:      %+v\n with last_token_usage: %+v",
			parsed["cumulative only"], parsed["with last_token_usage"])
	}
}

func mustJSONString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

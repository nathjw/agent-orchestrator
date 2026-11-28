package catalogsync_test

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/pricing/catalogsync"
)

// Break caught: the generator accepted fractional trailing zeroes that the
// runtime's stricter canonical decimal decoder rejected.
func TestGeneratedFractionalRatesLoadInRuntime(t *testing.T) {
	upstream := []byte(`{
"anthropic/a":{"litellm_provider":"anthropic","mode":"chat","input_cost_per_token":1,"output_cost_per_token":1},
"openai/o":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":0.0010,"output_cost_per_token":1.2300e-3},
"zai/z":{"litellm_provider":"zai","mode":"chat","input_cost_per_token":1,"output_cost_per_token":1}
}`)
	catalog, err := catalogsync.Catalog(upstream)
	if err != nil {
		t.Fatalf("runtime load generated catalog: %v", err)
	}
	one, zero := int64(1), int64(0)
	estimate, err := catalog.Snapshot().Estimate(domain.ModelUsageEvent{
		ProviderID:        domain.UsageProviderOpenAI,
		BillingProviderID: "openai",
		ModelID:           "o",
		MeasurementKind:   domain.UsageMeasurementNativeReported,
		Tokens: domain.UsageTokenMetrics{
			InputTokens: &one, CachedInputTokens: &zero, UncachedInputTokens: &one, OutputTokens: &one,
		},
	})
	if err != nil {
		t.Fatalf("runtime estimate generated rates: %v", err)
	}
	if estimate.TotalNanos == nil || *estimate.TotalNanos != 2_230_000 {
		t.Fatalf("runtime total = %v, want 2230000 nano-USD", estimate.TotalNanos)
	}
}

package domain

import "testing"

func TestOpenCodeV2ReviewerHarnessIsKnownAndDistinct(t *testing.T) {
	if ReviewerOpenCodeV2 != ReviewerHarness("opencode-v2") {
		t.Fatalf("ReviewerOpenCodeV2 = %q, want opencode-v2", ReviewerOpenCodeV2)
	}
	if ReviewerHarness("opencode").IsKnown() {
		t.Fatal("retired ID accepted")
	}
	for _, harness := range []ReviewerHarness{ReviewerOpenCodeV2} {
		if !harness.IsKnown() {
			t.Fatalf("%q.IsKnown() = false, want true", harness)
		}
	}
}

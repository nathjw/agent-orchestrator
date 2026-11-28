package domain

import "testing"

func TestOpenCodeV2HarnessIsKnownAndDistinct(t *testing.T) {
	if HarnessOpenCodeV2 != AgentHarness("opencode-v2") {
		t.Fatalf("HarnessOpenCodeV2 = %q, want opencode-v2", HarnessOpenCodeV2)
	}
	if HarnessOpenCodeV2 == HarnessOpenCode {
		t.Fatal("OpenCode 2 harness must remain distinct from OpenCode 1")
	}
	for _, harness := range []AgentHarness{HarnessOpenCode, HarnessOpenCodeV2} {
		if !harness.IsKnown() {
			t.Fatalf("%q.IsKnown() = false, want true", harness)
		}
	}
}

func TestDeepSeekHarnessIsKnown(t *testing.T) {
	if HarnessDeepSeek != AgentHarness("deepseek-harness") {
		t.Fatalf("HarnessDeepSeek = %q, want deepseek-harness", HarnessDeepSeek)
	}
	if !HarnessDeepSeek.IsKnown() {
		t.Fatal("HarnessDeepSeek.IsKnown() = false, want true")
	}
	found := false
	for _, harness := range AllHarnesses {
		if harness == HarnessDeepSeek {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("AllHarnesses does not contain HarnessDeepSeek")
	}
}

func TestSupportedHarnesses(t *testing.T) {
	want := map[AgentHarness]bool{
		"claude-code": true, "codex": true, "opencode": true, "opencode-v2": true,
		"grok": true, "qwen": true, "gemini": true, "copilot": true, "kimi": true,
		"deepseek-harness": true, "docker-agent": true,
	}
	for _, h := range AllHarnesses {
		if !want[h] {
			t.Fatalf("unexpected or duplicated selectable harness %q", h)
		}
		delete(want, h)
	}
	if len(want) != 0 {
		t.Fatalf("missing supported harnesses: %v", want)
	}
	if AgentHarness("unknown").IsKnown() {
		t.Fatal("unknown harness accepted")
	}
}

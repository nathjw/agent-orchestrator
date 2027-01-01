package domain

// AgentHarness identifies which agent CLI/runtime a session drives.
type AgentHarness string

// Supported agent harnesses.
const (
	HarnessClaudeCode AgentHarness = "claude-code"
	HarnessCodex      AgentHarness = "codex"
	HarnessOpenCodeV2 AgentHarness = "opencode-v2"
	HarnessDeepSeek   AgentHarness = "deepseek-harness"
	HarnessGrok       AgentHarness = "grok"
)

// AllHarnesses lists every supported harness. It is the canonical set used to
// validate user-supplied harness names (e.g. per-project role overrides).
var AllHarnesses = []AgentHarness{
	HarnessClaudeCode, HarnessCodex, HarnessOpenCodeV2, HarnessDeepSeek, HarnessGrok,
}

// SupportsAOMemories reports whether a harness can use AO file memories.
// Claude Code uses its own memory system.
func (h AgentHarness) SupportsAOMemories() bool {
	return h.IsKnown() && h != HarnessClaudeCode
}

// IsKnown reports whether h is one of the supported harnesses.
func (h AgentHarness) IsKnown() bool {
	for _, k := range AllHarnesses {
		if h == k {
			return true
		}
	}
	return false
}

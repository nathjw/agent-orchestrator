package sessionmanager

import (
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

var importedConfigKeys = map[domain.AgentHarness]string{
	domain.HarnessClaudeCode: "CLAUDE_CONFIG_DIR",
	domain.HarnessCodex:      "CODEX_HOME",
	domain.HarnessOpenCode:   "OPENCODE_DATA_DIR",
}

// writableTranscriptOwner also covers providers without a session registry.
// Node-based CLIs normally appear as their binary name or node in lsof output.
// This is best-effort evidence, not a substitute for provider writer locks.
var importedProcessNames = []string{"claude", "codex", "node"}

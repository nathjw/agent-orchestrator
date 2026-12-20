package sessionimport

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// harnessImporter keeps a provider's layout and parser in its own file.
// Registration adds one map entry here, its importedConfigKeys entry in
// session_manager, and one IMPORTABLE_AGENTS entry in the UI.
// The callbacks must only read provider state, confine file reads with os.Root
// (or open SQLite mode=ro), and return the exact CLI resume identity.
// Discovery sets sourceFiles.key to the native ID.
type harnessImporter struct {
	root     func(home string) string
	discover func(context.Context, string) ([]sourceFiles, error)
	read     func(context.Context, string, ...string) (transcript, error)
	// A source that is not an agent sets as to the agent its chats continue
	// on, and adopt writes a selected chat where that agent reads it.
	as    domain.AgentHarness
	adopt func(context.Context, transcript) (transcript, error)
}

// Keep entries immutable after package initialization: scans read them in parallel.
var harnessImporters = map[domain.AgentHarness]harnessImporter{
	domain.HarnessClaudeCode: {root: claudeRoot, discover: walkSources(domain.HarnessClaudeCode, "projects", jsonlKey), read: readClaudeTranscript},
	// Archived Codex threads are not resumable without unarchiving them in Codex.
	domain.HarnessCodex:    {root: codexRoot, discover: walkSources(domain.HarnessCodex, "sessions", codexKey), read: readCodexTranscript},
	domain.HarnessOpenCode: {root: openCodeRoot, discover: discoverOpenCode, read: readOpenCodeTranscript},
	conductorSource:        {root: conductorRoot, discover: discoverConductor, read: readConductorTranscript, as: domain.HarnessClaudeCode, adopt: writeConductorTranscript},
}

func claudeRoot(home string) string {
	return envOr("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
}
func codexRoot(home string) string { return envOr("CODEX_HOME", filepath.Join(home, ".codex")) }

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

// importTitle keeps list titles compact without cutting UTF-8 characters.
func importTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > 100 {
		return string(runes[:100]) + "…"
	}
	return text
}

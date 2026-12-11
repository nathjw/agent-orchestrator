package deepseekharnessacp

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
)

//go:embed compaction.mjs
var compactionScript []byte

func compactionSettings(dataDir string) ([]string, error) {
	digest := sha256.Sum256(compactionScript)
	dir := filepath.Join(dataDir, "agent-runtime", "deepseek-harness")
	script := filepath.Join(dir, fmt.Sprintf("compaction-%x.mjs", digest[:16]))
	if err := hookutil.AtomicWriteFile(script, compactionScript, 0o600); err != nil {
		return nil, err
	}
	patch, err := json.Marshal([]map[string]any{
		{"id": "acp", "disabled": true},
		{"insert": []map[string]any{{"id": "ao-acp-compaction", "name": script, "inject": []string{"acpAppStartup", "aoWorkerPolicy"}}}},
	})
	if err != nil {
		return nil, err
	}
	path := script + ".json"
	if err := hookutil.AtomicWriteFile(path, patch, 0o600); err != nil {
		return nil, err
	}
	return []string{"--patch", path}, nil
}

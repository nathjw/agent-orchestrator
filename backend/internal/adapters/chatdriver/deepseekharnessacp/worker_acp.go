package deepseekharnessacp

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
)

//go:embed worker_acp.mjs
var workerACPScript []byte

func workerACPSettings(dataDir string, strictTransfer bool) ([]string, error) {
	digest := sha256.Sum256(workerACPScript)
	dir := filepath.Join(dataDir, "agent-runtime", "deepseek-harness")
	script := filepath.Join(dir, fmt.Sprintf("worker-acp-%x.mjs", digest[:16]))
	if err := hookutil.AtomicWriteFile(script, workerACPScript, 0o600); err != nil {
		return nil, err
	}
	// The replacement ACP entry must wait for the same transfer guard as the
	// native entry. Manual compaction would invalidate the imported prefix.
	inject := []string{"acpAppStartup", "aoWorkerPolicy"}
	if strictTransfer {
		inject = append(inject, "aoConversationTransfer")
	}
	patch, err := json.Marshal([]map[string]any{
		{"id": "acp", "disabled": true},
		{"insert": []map[string]any{{
			"id": "ao-worker-acp", "name": script, "inject": inject,
			"config": map[string]bool{"manualCompaction": !strictTransfer},
		}}},
	})
	if err != nil {
		return nil, err
	}
	patchDigest := sha256.Sum256(patch)
	path := filepath.Join(dir, fmt.Sprintf("worker-acp-%x.json", patchDigest[:16]))
	if err := hookutil.AtomicWriteFile(path, patch, 0o600); err != nil {
		return nil, err
	}
	return []string{"--patch", path}, nil
}

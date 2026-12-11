package deepseekharness

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
)

//go:embed instructions.mjs
var instructionsScript []byte

// InstructionsSettingsArgs installs an immutable, invocation-owned native prompt
// section. It follows PolicySettingsArgs so every ACP entry point waits for both
// integrations, without replacing the harness's system prompt or shared config.
func InstructionsSettingsArgs(ctx context.Context, dataDir, sessionID, scope, prompt string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(dataDir) {
		return nil, fmt.Errorf("deepseek-harness: absolute AO data directory required for instructions")
	}
	dir := filepath.Join(dataDir, "agent-runtime", "deepseek-harness")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	scriptSum := sha256.Sum256(instructionsScript)
	script := filepath.Join(dir, fmt.Sprintf("instructions-%x.mjs", scriptSum[:16]))
	if err := hookutil.AtomicWriteFile(script, instructionsScript, 0o600); err != nil {
		return nil, err
	}
	promptSum := sha256.Sum256([]byte(sessionID + "\x00" + scope + "\x00" + prompt))
	file := filepath.Join(dir, fmt.Sprintf("instructions-%x.md", promptSum[:16]))
	if err := hookutil.AtomicWriteFile(file, []byte(prompt), 0o600); err != nil {
		return nil, err
	}
	raw, err := json.Marshal([]map[string]any{
		{"insert": []map[string]any{{"id": "ao-standing-instructions", "name": script, "config": map[string]string{"promptFile": file}}}},
		{"id": "ao-worker-policy", "inject": []string{"sandboxPolicy", "approval", "aoStandingInstructions"}},
	})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	patch := filepath.Join(dir, fmt.Sprintf("instructions-%x.json", sum[:16]))
	if err := hookutil.AtomicWriteFile(patch, raw, 0o600); err != nil {
		return nil, err
	}
	return []string{"--patch", patch}, nil
}

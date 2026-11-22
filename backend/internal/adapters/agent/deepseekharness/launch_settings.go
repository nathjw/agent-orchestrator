package deepseekharness

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// headlessSettingsArgs applies the selected route after DSH's shared home
// configuration. It never edits the user's profile or persisted defaults.
func headlessSettingsArgs(ctx context.Context, dataDir, sessionID string, config ports.AgentConfig) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	model, effort := strings.TrimSpace(config.Model), strings.TrimSpace(config.Effort)
	if model == "" && effort == "" {
		return nil, nil
	}
	var route []string
	if err := json.Unmarshal([]byte(model), &route); err != nil || len(route) != 2 || strings.TrimSpace(route[0]) == "" || strings.TrimSpace(route[1]) == "" {
		return nil, fmt.Errorf("deepseek-harness: model must be the provider/model choice published by DSH")
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil, fmt.Errorf("deepseek-harness: Orchestrator data directory required for launch settings")
	}
	settings := map[string]string{"provider": route[0], "model": route[1]}
	if effort != "" {
		settings["reasoningEffort"] = effort
	}
	overlay, err := json.Marshal([]map[string]any{{"id": "agent-default-model", "config": settings}})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(sessionID + "\x00" + string(overlay)))
	path := filepath.Join(dataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("launch-%x.json", digest[:16]))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("deepseek-harness: create launch settings directory: %w", err)
	}
	if err := hookutil.AtomicWriteFile(path, append(overlay, '\n'), 0o600); err != nil {
		return nil, fmt.Errorf("deepseek-harness: write launch settings: %w", err)
	}
	return []string{"--patch", path}, nil
}

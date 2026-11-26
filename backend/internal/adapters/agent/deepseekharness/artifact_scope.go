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
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

// ArtifactSettingsArgs grants only this AO session's artifact directory. DSH's
// workspace-write policy otherwise rejects it even when AO accepts permissions.
// The overlay is launch scoped; it never edits DSH_HOME or disables its sandbox.
func ArtifactSettingsArgs(ctx context.Context, dataDir, sessionID string, extraRoots ...string) ([]string, error) {
	if !localprofile.Enabled || dataDir == "" || sessionID == "" {
		return nil, nil
	}
	if !filepath.IsAbs(dataDir) {
		return nil, fmt.Errorf("deepseek-harness: absolute AO data directory required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if filepath.Base(sessionID) != sessionID || strings.ContainsAny(sessionID, "/\\") || sessionID == "." || sessionID == ".." {
		return nil, fmt.Errorf("deepseek-harness: invalid AO session id")
	}
	root := filepath.Join(dataDir, "artifacts", sessionID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("deepseek-harness: artifact directory must not be a symlink")
	}
	roots := []string{root}
	for _, extra := range extraRoots {
		if extra != "" {
			if !filepath.IsAbs(extra) {
				return nil, fmt.Errorf("absolute CLI mailbox required")
			}
			roots = append(roots, extra)
		}
	}
	overlay, err := json.Marshal([]map[string]any{{"id": "sandbox-policy", "config": map[string]any{"additionalWritableRoots": roots}}})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(overlay)
	file := filepath.Join(dataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("artifact-scope-%x.json", digest[:16]))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return nil, err
	}
	if err := hookutil.AtomicWriteFile(file, append(overlay, '\n'), 0o600); err != nil {
		return nil, err
	}
	return []string{"--patch", file}, nil
}

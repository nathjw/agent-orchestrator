package opencode

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// ValidatePromptTransport checks the encoded configuration without writing runtime state.
func (p *Plugin) ValidatePromptTransport(ctx context.Context, cfg ports.LaunchConfig, mode domain.SessionMode) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Terminal already transports its overlay through an AO-owned config file.
	if mode != domain.SessionModeChat {
		return nil
	}
	_, _, err := prepareACPLaunchConfig(cfg)
	return err
}

// PrepareACPLaunchConfig uses OpenCode's native file substitution, also used by
// its Terminal adapter. All permission modes reference the same private prompt
// snapshot; the user's config path and inline config precedence remain intact.
func PrepareACPLaunchConfig(ctx context.Context, cfg ports.LaunchConfig) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	content, path, err := prepareACPLaunchConfig(cfg)
	if err != nil {
		return "", err
	}
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", fmt.Errorf("opencode: create ACP prompt directory: %w", err)
		}
		if err := hookutil.AtomicWriteFile(path, []byte(cfg.SystemPrompt), 0o600); err != nil {
			return "", fmt.Errorf("opencode: write ACP prompt: %w", err)
		}
	}
	return content, nil
}

func prepareACPLaunchConfig(cfg ports.LaunchConfig) (content, path string, err error) {
	prompt := cfg.SystemPrompt
	if prompt != "" && cfg.DataDir != "" && cfg.SessionID != "" {
		if !filepath.IsAbs(cfg.DataDir) || strings.ContainsAny(cfg.DataDir, "{}\r\n") || cfg.SessionID == "." || cfg.SessionID == ".." || strings.ContainsAny(cfg.SessionID, "/\\") {
			return "", "", fmt.Errorf("opencode: ACP prompt requires an absolute data directory and a single session path component")
		}
		// Content-addressing prevents a later resume from changing the instructions
		// of an older process that has not yet loaded its config.
		path = filepath.Join(cfg.DataDir, "prompts", cfg.SessionID, fmt.Sprintf("opencode-acp-%x.md", sha256.Sum256([]byte(prompt))))
		prompt = "{file:" + filepath.ToSlash(path) + "}"
	}
	existing, ok := cfg.Env["OPENCODE_CONFIG_CONTENT"]
	if !ok {
		existing = os.Getenv("OPENCODE_CONFIG_CONTENT")
	}
	content, err = PrepareACPConfigContent(existing, prompt, cfg.Permissions)
	return content, path, err
}

package deepseekharnessacp

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/claudecode"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

//go:embed reviewer_policy.mjs
var reviewerPolicyScript []byte

// A launch-scoped final overlay prevents a user profile or environment default
// from silently widening the reviewer's file policy. Explicit approval choices
// retain DSH's workspace sandbox, independently of worker Bypass.
func reviewerSettings(ctx context.Context, cfg acpdriver.LaunchConfig) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(cfg.DataDir) {
		return nil, fmt.Errorf("deepseek reviewer requires an absolute data directory")
	}
	mode := "workspace-write"
	if cfg.ReadOnly {
		mode = "read-only"
	}
	patch := []map[string]any{
		{"id": "sandbox-policy", "config": map[string]any{"mode": mode}},
		{"id": "approval", "config": map[string]any{"policy": "ask"}},
	}
	// Reviewers have no reason to install plugins or delegate outside their
	// independent review. Their native session remains owned by the panel.
	for _, id := range []string{"tool-plugin-manager", "tool-agent-team", "tool-subagent-control", "tool-subagent", "tool-subagent-fork", "tool-workflow"} {
		patch = append(patch, map[string]any{"id": id, "disabled": true})
	}
	if cfg.ReadOnly {
		scriptSum := sha256.Sum256(reviewerPolicyScript)
		script := filepath.Join(cfg.DataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("reviewer-policy-%x.mjs", scriptSum[:16]))
		if err := os.MkdirAll(filepath.Dir(script), 0o700); err != nil {
			return nil, err
		}
		if err := hookutil.AtomicWriteFile(script, reviewerPolicyScript, 0o600); err != nil {
			return nil, err
		}
		patch = append(patch,
			map[string]any{"insert": []map[string]any{{"id": "ao-reviewer-policy", "name": script, "config": map[string]any{"workerID": cfg.Env["AO_REVIEW_WORKER_SESSION_ID"], "submitPattern": claudecode.ReviewerSubmitCommandPattern()}}}},
			// ACP must not accept even its first prompt until the native guard exists.
			map[string]any{"id": "acp", "inject": []string{"acpAppStartup", "aoWorkerPolicy", "aoReviewerPolicy"}},
		)
	}
	raw, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	path := filepath.Join(cfg.DataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("reviewer-%x.json", sum[:16]))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := hookutil.AtomicWriteFile(path, raw, 0o600); err != nil {
		return nil, err
	}
	return []string{"--patch", path}, nil
}

// Reads run in DSH's file sandbox. Wider access is never granted on a tool kind
// alone: only the centrally authored report/status commands, pinned to this
// worker, may request it. Missing tool metadata fails closed.
func reviewerReadOnly(cfg acpdriver.LaunchConfig) acpdriver.ReadOnlySession {
	return acpdriver.ReadOnlySession{PermissionPolicy: func(_ ports.PermissionMode, req acpsdk.RequestPermissionRequest) (acpsdk.PermissionOptionId, bool) {
		allow := false
		if req.ToolCall.Title != nil && *req.ToolCall.Title == "bash" {
			if input, ok := req.ToolCall.RawInput.(map[string]any); ok {
				command, _ := input["command"].(string)
				allow = claudecode.ReviewerCommandAllowed(command, cfg.Env["AO_REVIEW_WORKER_SESSION_ID"])
			}
		}
		for _, option := range req.Options {
			if allow && option.Kind == acpsdk.PermissionOptionKindAllowOnce {
				return option.OptionId, true
			}
			if !allow && option.Kind == acpsdk.PermissionOptionKindRejectOnce {
				return option.OptionId, true
			}
		}
		return acpdriver.CancelPermission, true
	}}
}

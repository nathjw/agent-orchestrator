package deepseekharness

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

//go:embed worker_policy.mjs
var workerPolicyScript []byte

// ErrStartupIntegrationUnavailable identifies a launch-time integration that
// cannot be repaired by writing policy into an already-running provider.
var ErrStartupIntegrationUnavailable = errors.New("DSH startup policy integration unavailable")

// PolicyIntegrationVersion identifies the launch-time native policy reader.
func PolicyIntegrationVersion() string {
	sum := sha256.Sum256(workerPolicyScript)
	return fmt.Sprintf("%x", sum[:])
}

// CheckPolicyIntegration is read-only. In particular, absence never authorizes
// fabricating a policy reader for a process that was launched without one.
func CheckPolicyIntegration(ctx context.Context, dataDir, sessionID, scope string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	raw, err := os.ReadFile(policySelectionPath(dataDir, sessionID, scope))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: policy selection missing", ErrStartupIntegrationUnavailable)
	}
	if err != nil {
		return err
	}
	var selection map[string]string
	if err := json.Unmarshal(raw, &selection); err != nil {
		return err
	}
	if _, ok := selection["mode"]; !ok {
		return errors.New("DSH policy selection is malformed")
	}
	// The original policy reader used this exact protocol without a version.
	// Keep it compatible; versioned readers fence future script changes.
	version := selection["integration"]
	if version == "" {
		version = "eb1093adb6c27d0349fef8db1dd79bb0f972d601da694e47796bb1c310e5e47d"
	}
	if version != PolicyIntegrationVersion() {
		return fmt.Errorf("%w: policy integration changed", ErrStartupIntegrationUnavailable)
	}
	return nil
}

// WorkerSandboxMode deliberately excludes reviewer policy. Empty preserves DSH's
// profile and saved choices. Approval remains ask: never means reject in DSH.
func WorkerSandboxMode(mode ports.PermissionMode) string {
	switch ports.NormalizePermissionMode(mode) {
	case ports.PermissionModeAuto, ports.PermissionModeAcceptEdits:
		return "workspace-write"
	case ports.PermissionModeBypassPermissions:
		return "danger-full-access"
	default:
		return ""
	}
}

// AutoApprovalKinds is shared by the ACP Chat answerer and Terminal bridge.
// A wildcard means allow the native one-shot request regardless of tool kind.
func AutoApprovalKinds(mode ports.PermissionMode) []string {
	switch ports.NormalizePermissionMode(mode) {
	case ports.PermissionModeAuto, ports.PermissionModeBypassPermissions:
		return []string{"*"}
	case ports.PermissionModeAcceptEdits:
		return []string{"edit", "delete", "move"}
	default:
		return nil
	}
}

func policySelectionPath(dataDir, sessionID, scope string) string {
	sum := sha256.Sum256([]byte(sessionID + "\x00" + scope))
	return filepath.Join(dataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("policy-selection-%x.json", sum[:16]))
}

// WritePolicySelection changes only the next turn's choice. The native plugin
// applies it once per turn, using supported setters on the exact live Session.
func WritePolicySelection(ctx context.Context, dataDir, sessionID, scope, mode string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(dataDir) {
		return fmt.Errorf("deepseek-harness: absolute AO data directory required")
	}
	path := policySelectionPath(dataDir, sessionID, scope)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]string{"mode": mode, "integration": PolicyIntegrationVersion()})
	if err != nil {
		return err
	}
	return hookutil.AtomicWriteFile(path, raw, 0o600)
}

// UpdatePolicySelection refuses providers launched before this integration.
// Their native process has no policy reader; staging a file would falsely
// claim the next turn can apply its permission selection.
func UpdatePolicySelection(ctx context.Context, dataDir, sessionID, scope, mode string) error {
	if err := CheckPolicyIntegration(ctx, dataDir, sessionID, scope); err != nil {
		return fmt.Errorf("DSH native policy integration unavailable; reopen the provider after its current turn settles: %w", err)
	}
	return WritePolicySelection(ctx, dataDir, sessionID, scope, mode)
}

// PolicySettingsArgs composes native mode selection and session-owned roots
// without replacing sandbox-policy config (Cordis patches do not deep merge).
func PolicySettingsArgs(ctx context.Context, dataDir, sessionID, scope, mode string, artifacts bool, extraRoots ...string) ([]string, error) {
	if !filepath.IsAbs(dataDir) {
		return nil, fmt.Errorf("deepseek-harness: absolute AO data directory required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if filepath.Base(sessionID) != sessionID || strings.ContainsAny(sessionID, "/\\") || sessionID == "." || sessionID == ".." {
		return nil, fmt.Errorf("deepseek-harness: invalid AO session id")
	}
	roots := []string{}
	if artifacts {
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
		roots = append(roots, root)
	}
	for _, extra := range extraRoots {
		if extra != "" {
			if !filepath.IsAbs(extra) {
				return nil, fmt.Errorf("absolute CLI mailbox required")
			}
			roots = append(roots, extra)
		}
	}
	if err := WritePolicySelection(ctx, dataDir, sessionID, scope, mode); err != nil {
		return nil, err
	}
	scriptSum := sha256.Sum256(workerPolicyScript)
	script := filepath.Join(dataDir, "agent-runtime", "deepseek-harness", fmt.Sprintf("worker-policy-%x.mjs", scriptSum[:16]))
	if err := hookutil.AtomicWriteFile(script, workerPolicyScript, 0o600); err != nil {
		return nil, err
	}
	overlay, err := json.Marshal([]map[string]any{
		{"insert": []map[string]any{{"id": "ao-worker-policy", "name": script, "config": map[string]any{"selection": policySelectionPath(dataDir, sessionID, scope), "additionalWritableRoots": roots}}}},
		{"id": "acp", "inject": []string{"acpAppStartup", "aoWorkerPolicy"}},
	})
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

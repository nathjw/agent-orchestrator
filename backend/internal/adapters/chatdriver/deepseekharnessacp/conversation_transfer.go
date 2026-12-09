package deepseekharnessacp

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/deepseekharness"
	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	acpdriver "github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/acp"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

//go:embed transfer_policy.mjs
var transferPolicyScript []byte

func (d *workspaceDriver) ImportConversation(ctx context.Context, req ports.ConversationSeedRequest) (ports.ConversationSeed, error) {
	importer, ok := d.plugin.(ports.ChatConversationSeeder)
	if !ok {
		return ports.ConversationSeed{}, errors.New("installed DSH has no strict import capability")
	}
	return importer.ImportConversation(ctx, req)
}

// transferSettings restores launch policy from a daemon-owned immutable bundle.
// The client cannot supply a bundle path or raw provider identity.
func transferSettings(ctx context.Context, cfg acpdriver.LaunchConfig) ([]string, error) {
	if cfg.ProviderConversationID == "" {
		return nil, nil
	}
	if _, err := uuid.Parse(cfg.ProviderConversationID); err != nil {
		return nil, err
	}
	path := filepath.Join(cfg.DataDir, "conversation-transfers", cfg.ProviderConversationID+".json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if cfg.FullTransfer {
			return nil, errors.New("full transfer manifest missing; refusing empty fallback")
		}
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var bundle struct {
		Child  string                   `json:"child"`
		Model  string                   `json:"model"`
		Export ports.ConversationExport `json:"export"`
	}
	if json.Unmarshal(raw, &bundle) != nil || bundle.Child != cfg.ProviderConversationID || bundle.Export.Workspace != cfg.WorkspacePath || bundle.Model != cfg.Model {
		return nil, errors.New("full transfer manifest does not match resumed workspace or model")
	}
	sum := sha256.Sum256(raw)
	if cfg.FullTransfer && hex.EncodeToString(sum[:]) != cfg.TransferDigest {
		return nil, errors.New("full transfer manifest digest differs from committed binding")
	}
	dir := filepath.Join(cfg.DataDir, "agent-runtime", "deepseek-harness")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	script := filepath.Join(dir, "transfer-policy.mjs")
	if err := hookutil.AtomicWriteFile(script, transferPolicyScript, 0o600); err != nil {
		return nil, err
	}
	patch := []map[string]any{
		{"id": "compaction-basic", "config": map[string]any{"auto": false}},
		{"id": "tool-result-pruner", "disabled": true},
		{"id": "image-offload", "disabled": true},
		{"insert": []map[string]any{{"id": "ao-conversation-transfer", "name": script, "config": map[string]any{"bundle": path, "bundleDigest": hex.EncodeToString(sum[:])}}}},
		{"id": "acp", "inject": []string{"acpAppStartup", "aoWorkerPolicy", "aoConversationTransfer"}},
	}
	data, err := json.Marshal(patch)
	if err != nil {
		return nil, err
	}
	patchPath := filepath.Join(dir, fmt.Sprintf("transfer-%s.json", cfg.ProviderConversationID))
	if err := hookutil.AtomicWriteFile(patchPath, data, 0o600); err != nil {
		return nil, err
	}
	return []string{"--patch", patchPath}, nil
}

func transferHistory(cfg acpdriver.LaunchConfig, id string, snapshot deepseekharness.NativeSessionSnapshot) ([]ports.ChatEvent, error) {
	path := filepath.Join(cfg.DataDir, "conversation-transfers", id+".json")
	if _, err := os.Stat(path); err == nil {
		// The native importer marks the exact completed inherited prefix. It is
		// already represented by Claude's Chat rows and carries no new DSH usage.
		if snapshot.InheritedEventCount <= 0 || snapshot.InheritedEventCount >= len(snapshot.Events) || snapshot.Events[snapshot.InheritedEventCount].Type != "session/end-seed" {
			return nil, errors.New("full transfer inherited boundary missing")
		}
		snapshot.Events = snapshot.Events[snapshot.InheritedEventCount+1:]
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return nativeHistory(id, snapshot)
}

func (d *workspaceDriver) PreflightConversationTransfer(ctx context.Context, cfg ports.ChatStartConfig) error {
	importer, ok := d.plugin.(ports.ChatConversationSeeder)
	if !ok {
		return errors.New("installed DSH has no strict import capability")
	}
	return importer.PreflightConversationTransfer(ctx, cfg)
}

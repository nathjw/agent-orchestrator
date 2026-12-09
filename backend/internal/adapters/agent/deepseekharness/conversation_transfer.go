package deepseekharness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

// ImportConversation publishes no controller or model request. The immutable
// bundle is the operation's ownership journal, written before native persistence.
func (p *Plugin) ImportConversation(ctx context.Context, req ports.ConversationSeedRequest) (ports.ConversationSeed, error) {
	var seed ports.ConversationSeed
	if req.OperationID == "" || req.Target.SessionID == "" || !filepath.IsAbs(req.Target.DataDir) || req.Export.Workspace != req.Target.WorkspacePath {
		return seed, errors.New("full transfer requires operation, task and workspace bindings")
	}
	key := sha256.Sum256([]byte(string(req.Target.SessionID) + "\x00" + req.OperationID))
	child := uuid.NewSHA1(uuid.NameSpaceOID, key[:]).String()
	bundle, err := json.Marshal(struct {
		Child     string                   `json:"child"`
		Operation string                   `json:"operation"`
		Model     string                   `json:"model"`
		Export    ports.ConversationExport `json:"export"`
	}{child, req.OperationID, req.Target.Model, req.Export})
	if err != nil {
		return seed, err
	}
	root := filepath.Join(req.Target.DataDir, "conversation-transfers")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return seed, err
	}
	path := filepath.Join(root, child+".json")
	if err := publishTransferBundle(path, bundle); err != nil {
		return seed, err
	}
	digest := sha256.Sum256(bundle)
	raw, err := p.nativeSessionCommand(ctx, child, req.Target.WorkspacePath, req.Target.DataDir, req.Target.Env, map[string]any{
		"operation": "import", "child": child, "stagingRoot": root, "bundle": path, "bundleDigest": hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return seed, err
	}
	var result struct {
		Child            string `json:"child"`
		Events           int    `json:"events"`
		Messages         int    `json:"messages"`
		ProjectionDigest string `json:"projectionDigest"`
	}
	if json.Unmarshal(raw, &result) != nil || result.Child != child || result.Events <= 0 || result.Messages <= 0 || len(result.ProjectionDigest) != 64 {
		return seed, errors.New("invalid native transfer verification response")
	}
	return ports.ConversationSeed{ConversionVersion: 1, DSHVersion: "0.2.2-rc.5", FormatVersion: 4, SourceNativeID: req.Export.NativeID, SourceLeaf: req.Export.Leaf, NativeID: child, BundlePath: path, BundleDigest: hex.EncodeToString(digest[:]), SourceDigest: req.Export.Digest, ProjectionDigest: result.ProjectionDigest, Events: result.Events, Messages: result.Messages}, nil
}

func publishTransferBundle(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".transfer-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	// A hard link publishes a complete file without ever replacing an existing
	// operation. A crash before this point leaves only an unreferenced temp file.
	if err = os.Link(f.Name(), path); err == nil {
		dir, openErr := os.Open(filepath.Dir(path))
		if openErr != nil {
			return openErr
		}
		defer func() { _ = dir.Close() }()
		return dir.Sync()
	}
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	existing, readErr := os.ReadFile(path)
	if readErr != nil {
		return readErr
	}
	if !bytes.Equal(existing, data) {
		return fmt.Errorf("full transfer operation already binds different source or model; left untouched")
	}
	return nil
}

// PreflightConversationTransfer validates the installed native API before the
// source controller is stopped. It performs no inference or native import.
func (p *Plugin) PreflightConversationTransfer(ctx context.Context, cfg ports.ChatStartConfig) error {
	var route []string
	if json.Unmarshal([]byte(cfg.Model), &route) != nil || len(route) != 2 || route[0] == "" || route[1] == "" {
		return errors.New("full transfer requires an explicit configured DSH model route")
	}
	_, err := p.nativeSessionCommand(ctx, uuid.Nil.String(), cfg.WorkspacePath, cfg.DataDir, cfg.Env, map[string]any{"operation": "transfer-check"})
	if err != nil {
		return fmt.Errorf("full transfer requires validated DSH 0.2.2-rc.5 / format 4 and native persistence: %w", err)
	}
	return nil
}

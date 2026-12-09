package deepseekharness

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/agent/hookutil"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

//go:embed native_session.mjs
var nativeSessionScript []byte

//go:embed transfer_seed.mjs
var transferSeedScript []byte

//go:embed transfer_import.mjs
var transferImportScript []byte

// NativeSessionSnapshot is provider-owned data, consumed only by the two DSH
// adapters. The helper reads through DSH's versioned persistence API and leases.
type NativeSessionSnapshot struct {
	Header struct {
		ID  string `json:"id"`
		Cwd string `json:"cwd"`
	} `json:"header"`
	Events              []NativeSessionEvent `json:"events"`
	InheritedEventCount int                  `json:"inheritedEventCount"`
	Projection          *struct {
		Messages []json.RawMessage `json:"messages"`
		Header   json.RawMessage   `json:"header"`
		Context  json.RawMessage   `json:"context"`
	} `json:"projection"`
	ProjectionWarning string `json:"projectionWarning"`
}

// NativeSessionEvent is one validated record read through DSH persistence.
type NativeSessionEvent struct {
	Type string          `json:"type"`
	Seq  int             `json:"seq"`
	Time int64           `json:"time"`
	Data json.RawMessage `json:"data"`
}

// NativeConversationID bridges the UUID shared by DSH's ACP and Terminal client.
func (p *Plugin) NativeConversationID(ctx context.Context, ref ports.SessionRef, mode domain.SessionMode, providerID string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	id := providerID
	if mode == domain.SessionModeTUI {
		id = ref.Metadata[ports.MetadataKeyAgentSessionID]
	}
	_, err := uuid.Parse(id)
	return id, err == nil, nil
}

// NativeConversationExists requires a readable native history in this workspace.
func (p *Plugin) NativeConversationExists(ctx context.Context, ref ports.SessionRef, id string, env map[string]string) (bool, error) {
	_, err := p.ReadNativeSession(ctx, id, ref.WorkspacePath, ref.DataDir, env)
	return err == nil, err
}

// ReadNativeSession does actual provider I/O on every call. A missing, stale or
// unsupported store is an error, never proof that existing context is empty.
func (p *Plugin) ReadNativeSession(ctx context.Context, id, cwd, dataDir string, env map[string]string) (NativeSessionSnapshot, error) {
	var snapshot NativeSessionSnapshot
	data, err := p.nativeSessionCommand(ctx, id, cwd, dataDir, env, map[string]any{"operation": "read"})
	if err != nil {
		return snapshot, err
	}
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return snapshot, errors.New("deepseek-harness: invalid native history response")
	}
	return snapshot, nil
}

// ForkNativeSession copies a settled root session with DSH's native fork API.
func (p *Plugin) ForkNativeSession(ctx context.Context, id, sourceWorkspace, cut string, target ports.ForkTarget) (string, error) {
	if target.SessionID == "" || !filepath.IsAbs(target.WorkspacePath) {
		return "", errors.New("deepseek-harness: fork destination and session id required")
	}
	src, err := filepath.EvalSymlinks(sourceWorkspace)
	if err != nil {
		return "", err
	}
	dst, err := filepath.EvalSymlinks(target.WorkspacePath)
	if err != nil {
		return "", err
	}
	// Stable identity and seed timestamp make interrupted publication retryable.
	sum := sha256.Sum256([]byte(id + "\x00" + string(target.SessionID) + "\x00" + dst + "\x00" + cut))
	child := uuid.NewSHA1(uuid.NameSpaceOID, sum[:]).String()
	_, err = p.nativeSessionCommand(ctx, id, src, target.DataDir, target.Env, map[string]any{
		"operation": "fork", "target": dst, "child": child, "cut": cut,
	})
	return child, err
}

type nativeOutput struct {
	bytes.Buffer
	limit int
}

func (b *nativeOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("native history output exceeds limit")
	}
	return b.Buffer.Write(p)
}

func (p *Plugin) nativeSessionCommand(ctx context.Context, id, cwd, dataDir string, env map[string]string, request map[string]any) ([]byte, error) {
	if _, err := uuid.Parse(id); err != nil {
		return nil, errors.New("deepseek-harness: invalid native session id")
	}
	if !filepath.IsAbs(cwd) {
		return nil, errors.New("deepseek-harness: native workspace must be absolute")
	}
	if dataDir == "" {
		dataDir = os.Getenv("AO_DATA_DIR")
	}
	if dataDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dataDir = filepath.Join(home, ".ao")
	}
	if !filepath.IsAbs(dataDir) {
		return nil, errors.New("deepseek-harness: absolute AO data directory required")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	binary, err := p.deepseekBinary(ctx)
	if err != nil {
		return nil, err
	}
	// npm POSIX installs are symlinks to the package entrypoint. Use the same
	// installed module graph as the executable, never an AO-downloaded SDK.
	entry, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return nil, err
	}
	if isWindowsBatchFile(entry) {
		content, err := os.ReadFile(entry)
		if err != nil {
			return nil, err
		}
		program, ok := npmShimInvocation(filepath.Dir(entry), string(content))
		if !ok || !program.UsesInterpreter {
			return nil, errors.New("deepseek-harness: native session API requires a Node package installation")
		}
		entry = program.Target
	}
	if content, readErr := os.ReadFile(entry); readErr == nil && bytes.HasPrefix(content, []byte("#!/bin/sh")) {
		// Supported fixed Node wrappers only; never execute shell text to discover
		// an installation or guess a different package graph.
		found := ""
		for _, line := range strings.Split(string(content), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 4 && fields[0] == "exec" && (filepath.Base(fields[1]) == "node" || filepath.Base(fields[1]) == "nodejs") && fields[3] == `"$@"` && filepath.IsAbs(fields[2]) {
				if found != "" {
					return nil, errors.New("deepseek-harness: ambiguous Node wrapper")
				}
				found = fields[2]
			}
		}
		if found == "" {
			return nil, errors.New("deepseek-harness: unsupported native API wrapper")
		}
		entry, err = filepath.EvalSymlinks(found)
		if err != nil {
			return nil, err
		}
	}
	node := resolveNodeRuntime(filepath.Dir(binary), exec.LookPath)
	if node == "" {
		return nil, errors.New("deepseek-harness: Node runtime required for native session API")
	}
	home := strings.TrimSpace(env["DSH_HOME"])
	if home == "" {
		home = strings.TrimSpace(os.Getenv("DSH_HOME"))
	}
	if home == "" {
		user, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		home = filepath.Join(user, ".dsh")
	}
	home, err = filepath.EvalSymlinks(home)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dataDir, "agent-runtime", "deepseek-harness", "native-session.mjs")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := hookutil.AtomicWriteFile(path, nativeSessionScript, 0o600); err != nil {
		return nil, err
	}
	for name, script := range map[string][]byte{"transfer_seed.mjs": transferSeedScript, "transfer_import.mjs": transferImportScript} {
		if err := hookutil.AtomicWriteFile(filepath.Join(filepath.Dir(path), name), script, 0o600); err != nil {
			return nil, err
		}
	}
	request["id"], request["cwd"], request["home"], request["binary"] = id, cwd, home, entry
	input, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	cmd := aoprocess.CommandContext(ctx, node, path)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	cmd.Stdin = bytes.NewReader(input)
	out := &nativeOutput{limit: 64 << 20}
	stderr := &nativeOutput{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = out, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("deepseek-harness: native session API failed (installed persistence contract or workspace validation): %w", err)
	}
	return out.Bytes(), nil
}

var _ ports.AgentNativeSessionForker = (*Plugin)(nil)
var _ ports.AgentInterfaceHandoff = (*Plugin)(nil)
var _ ports.AgentInterfaceHandoffHistoryProbe = (*Plugin)(nil)

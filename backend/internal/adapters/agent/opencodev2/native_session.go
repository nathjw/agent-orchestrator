package opencodev2

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/opencodeidentity"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	aoprocess "github.com/aoagents/agent-orchestrator/backend/internal/process"
)

var _ ports.AgentNativeSessionForker = (*Plugin)(nil)
var _ ports.AgentInterfaceHandoff = (*Plugin)(nil)
var _ ports.AgentInterfaceHandoffHistoryProbe = (*Plugin)(nil)

var nativeSessionID = regexp.MustCompile(`^ses_[A-Za-z0-9]{13,60}$`)
var nativeMessageID = regexp.MustCompile(`^msg_[A-Za-z0-9]{13,60}$`)
var errNativeSessionMissing = errors.New("opencode-v2: native session not found")

// NativeConversationID keeps the major-version envelope across both surfaces.
// The native CLI receives the raw id only after decoding that envelope.
func (p *Plugin) NativeConversationID(ctx context.Context, ref ports.SessionRef, mode domain.SessionMode, providerID string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	if mode == domain.SessionModeChat {
		if providerID == "" {
			return "", false, nil
		}
		id, err := opencodeidentity.Decode(domain.HarnessOpenCodeV2, providerID)
		return providerID, nativeSessionID.MatchString(id), err
	}
	if selected, managed, err := nativeUIIdentity(ref, ref.Metadata[ports.MetadataKeyRuntimeLaunchID]); managed || err != nil {
		return opencodeidentity.Encode(domain.HarnessOpenCodeV2, selected), selected != "", err
	}
	id := ref.Metadata[ports.MetadataKeyAgentSessionID]
	if strings.HasPrefix(id, "ao-harness:") {
		raw, err := opencodeidentity.Decode(domain.HarnessOpenCodeV2, id)
		return id, nativeSessionID.MatchString(raw), err
	}
	return opencodeidentity.Encode(domain.HarnessOpenCodeV2, id), nativeSessionID.MatchString(id), nil
}

// NativeConversationExists verifies the exported identity and bound workspace.
func (p *Plugin) NativeConversationExists(ctx context.Context, ref ports.SessionRef, id string, env map[string]string) (bool, error) {
	raw := id
	if strings.HasPrefix(id, "ao-harness:") {
		var err error
		raw, err = opencodeidentity.Decode(domain.HarnessOpenCodeV2, id)
		if err != nil {
			return false, err
		}
	}
	doc, err := p.exportSession(ctx, raw, ref.WorkspacePath, env)
	if errors.Is(err, errNativeSessionMissing) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return validateNativeExport(doc, raw, ref.WorkspacePath)
}

// ForkNativeSession uses the v2 flat event export and native --directory import.
// It never writes OpenCode's database. The deterministic copy is reusable only
// if its stored history exactly matches the selected source prefix.
func (p *Plugin) ForkNativeSession(ctx context.Context, id, sourceWorkspace, cut string, target ports.ForkTarget) (string, error) {
	if strings.HasPrefix(id, "ao-harness:") {
		var err error
		id, err = opencodeidentity.Decode(domain.HarnessOpenCodeV2, id)
		if err != nil {
			return "", err
		}
	}
	if !nativeSessionID.MatchString(id) || !filepath.IsAbs(target.WorkspacePath) || !filepath.IsAbs(target.DataDir) || target.SessionID == "" {
		return "", errors.New("opencode-v2 fork: valid native id, destination, data directory and AO session id required")
	}
	src, err := filepath.EvalSymlinks(sourceWorkspace)
	if err != nil {
		return "", err
	}
	dst, err := filepath.EvalSymlinks(target.WorkspacePath)
	if err != nil {
		return "", err
	}
	doc, err := p.exportSession(ctx, id, src, target.Env)
	if err != nil {
		return "", err
	}
	if _, err := validateNativeExport(doc, id, src); err != nil {
		return "", err
	}
	if cut == "" {
		messages, _ := doc["messages"].([]any) // validated by validateNativeExport
		settled := false
		for i := len(messages) - 1; i >= 0; i-- {
			last, _ := messages[i].(map[string]any)
			if last["type"] == "model-switched" || last["type"] == "agent-switched" {
				continue
			}
			settled = last["type"] == "idle"
			break
		}
		if !settled {
			return "", errors.New("opencode-v2: source native turn is not settled")
		}
	}
	child := copiedNativeID(id, string(target.SessionID)+"\x00"+dst+"\x00"+cut)
	if err := relocateExport(doc, id, child, dst, cut); err != nil {
		return "", err
	}
	if existing, err := p.exportSession(ctx, child, dst, target.Env); err == nil {
		if err := verifyNativeCopy(existing, doc, child, dst); err != nil {
			return "", err
		}
		return child, nil
	} else if !errors.Is(err, errNativeSessionMissing) {
		return "", err
	}
	staging := filepath.Join(target.DataDir, "fork-staging")
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(staging, "opencode-v2-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	data, err := json.Marshal(doc)
	if err != nil {
		return "", err
	}
	file := filepath.Join(dir, "session.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		return "", err
	}
	if _, err := p.nativeCommand(ctx, dst, target.Env, "session", "import", "--standalone", "--directory", dst, file); err != nil {
		return "", err
	}
	copied, err := p.exportSession(ctx, child, dst, target.Env)
	if err != nil {
		return "", err
	}
	if err := verifyNativeCopy(copied, doc, child, dst); err != nil {
		return "", err
	}
	return child, nil
}

func validateNativeExport(doc map[string]any, id, cwd string) (bool, error) {
	info, _ := doc["info"].(map[string]any)
	location, _ := info["location"].(map[string]any)
	actual, _ := location["directory"].(string)
	resolved, err := filepath.EvalSymlinks(actual)
	want, wantErr := filepath.EvalSymlinks(cwd)
	if info["id"] != id || err != nil || wantErr != nil || resolved != want {
		return false, errors.New("opencode-v2: native history identity or working directory mismatch")
	}
	_, ok := doc["messages"].([]any)
	if !ok {
		return false, errors.New("opencode-v2: export has no event list")
	}
	return true, nil
}

func relocateExport(doc map[string]any, source, child, cwd, cut string) error {
	info, _ := doc["info"].(map[string]any)
	messages, ok := doc["messages"].([]any)
	if info["id"] != source || !ok {
		return errors.New("opencode-v2: malformed native export")
	}
	if cut != "" {
		found := -1
		for i, raw := range messages {
			if m, ok := raw.(map[string]any); ok && m["id"] == cut && m["type"] == "assistant" {
				found = i
			}
		}
		if found < 0 {
			return errors.New("opencode-v2: selected reply is absent from native history")
		}
		end := found + 1
		// Retain the native settlement for the selected reply when present.
		// A child opened in Terminal must remain forkable before another prompt.
		if end < len(messages) {
			if next, ok := messages[end].(map[string]any); ok && next["type"] == "idle" {
				end++
			}
		}
		messages = messages[:end]
	}
	ids := map[string]string{source: child}
	for _, raw := range messages {
		m, ok := raw.(map[string]any)
		if !ok {
			return errors.New("opencode-v2: malformed native event")
		}
		id, _ := m["id"].(string)
		if !nativeMessageID.MatchString(id) {
			return errors.New("opencode-v2: malformed native event identity")
		}
		ids[id] = copiedNativeID(id, child)
	}
	// Rewrite identity references only. User text, reasoning and historical tool
	// results are evidence and must not be searched/replaced as arbitrary text.
	var rewrite func(any)
	rewrite = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			for k, value := range v {
				if k == "id" || k == "sessionID" || k == "messageID" || k == "parentID" {
					if s, ok := value.(string); ok {
						if replacement, exists := ids[s]; exists {
							v[k] = replacement
						}
					}
				} else {
					rewrite(value)
				}
			}
		case []any:
			for _, item := range v {
				rewrite(item)
			}
		}
	}
	for _, message := range messages {
		rewrite(message)
	}
	info["id"] = child
	info["location"] = map[string]any{"directory": cwd}
	delete(info, "parentID")
	delete(info, "parent")
	doc["messages"] = messages
	return nil
}

// Keep the native prefix, timestamp, alphabet and length, changing only the
// random component. Export/import remains readable by native TUI ID parsers.
func copiedNativeID(id, salt string) string {
	sum := sha256.Sum256([]byte(salt + "\x00" + id))
	tail := new(big.Int).SetBytes(sum[:]).Text(62)
	for len(tail) < len(id)-16 {
		tail = "0" + tail
	}
	return id[:16] + tail[:len(id)-16]
}

func verifyNativeCopy(got, want map[string]any, id, cwd string) error {
	if _, err := validateNativeExport(got, id, cwd); err != nil {
		return err
	}
	if !reflect.DeepEqual(got["messages"], want["messages"]) {
		return errors.New("opencode-v2: native copy differs from selected history; existing copy left untouched")
	}
	return nil
}

func (p *Plugin) exportSession(ctx context.Context, id, cwd string, env map[string]string) (map[string]any, error) {
	if !nativeSessionID.MatchString(id) {
		return nil, errors.New("opencode-v2: invalid native session id")
	}
	data, err := p.nativeCommand(ctx, cwd, env, "session", "export", "--standalone", id)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&doc); err != nil {
		return nil, errors.New("opencode-v2: invalid native session export")
	}
	return doc, nil
}

type cappedOutput struct {
	bytes.Buffer
	limit int
}

func (b *cappedOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("native session output exceeds limit")
	}
	return b.Buffer.Write(p)
}

func (p *Plugin) nativeCommand(ctx context.Context, cwd string, env map[string]string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	binary := p.nativeBinary
	if binary == "" {
		var err error
		binary, err = p.ResolveBinary(ctx)
		if err != nil {
			return nil, err
		}
	}
	dataHome, err := DataHome(ctx)
	if err != nil {
		return nil, err
	}
	cmd := aoprocess.CommandContext(ctx, binary, args...)
	cmd.Dir = cwd
	cmd.Env = os.Environ()
	for k, v := range env {
		if k != "XDG_DATA_HOME" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "XDG_DATA_HOME="+dataHome)
	stdout := &cappedOutput{limit: 64 << 20}
	stderr := &cappedOutput{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(args) == 4 && args[1] == "export" && strings.TrimSpace(stderr.String()) == "Session not found: "+args[3] {
			return nil, errNativeSessionMissing
		}
		return nil, fmt.Errorf("opencode-v2: native session command failed: %w", err)
	}
	return stdout.Bytes(), nil
}

package opencodev2

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/opencodeidentity"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

var nativeLaunchID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// This fixed script only expands an AO-owned launch id into a private state
// directory, then execs the original argv. Native TUI/server behavior is intact;
// no command, prompt, model or path is interpolated into shell source.
const terminalStateScript = `case "$AO_RUNTIME_LAUNCH_ID" in ""|*[!A-Za-z0-9_-]*) echo 'OpenCode: missing runtime launch identity' >&2; exit 2;; esac
state="$1/$AO_RUNTIME_LAUNCH_ID"
shift
umask 077
mkdir -p "$state" || exit 1
export XDG_STATE_HOME="$state"
exec "$@"`

func terminalStateRoot(dataDir, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(dataDir, "agent-runtime", "opencode-v2", "terminal-state", fmt.Sprintf("%x", sum[:16]))
}

func withTerminalState(argv []string, cfg ports.LaunchConfig) []string {
	if runtime.GOOS == "windows" || cfg.DataDir == "" || cfg.SessionID == "" {
		return argv
	}
	return append([]string{"sh", "-c", terminalStateScript, "ao-opencode-state", terminalStateRoot(cfg.DataDir, cfg.SessionID)}, argv...)
}

// nativeUIIdentity reads only a fresh, launch-owned native UI tab file. The
// TUI writes it after selecting a real session. Unlike a restore argv/hint, this
// is provider acknowledgement even when no execution/plugin event is emitted.
// Multiple tabs/scopes are ambiguous and therefore cannot certify handoff.
func nativeUIIdentity(ref ports.SessionRef, launch string) (id string, managed bool, err error) {
	if ref.DataDir == "" || ref.ID == "" || !nativeLaunchID.MatchString(launch) {
		return "", false, nil
	}
	root := filepath.Join(terminalStateRoot(ref.DataDir, ref.ID), launch)
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return "", false, nil
	} else if err != nil {
		return "", true, err
	}
	file, err := os.Open(filepath.Join(root, "opencode", "latest", "tui", "tabs.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "", true, nil
	}
	if err != nil {
		return "", true, err
	}
	defer func() { _ = file.Close() }()
	data, err := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if err != nil {
		return "", true, err
	}
	if len(data) > 1<<20 {
		return "", true, errors.New("opencode-v2: native UI state exceeds limit")
	}
	type tab struct {
		SessionID string `json:"sessionID"`
	}
	type scope struct {
		Tabs []tab `json:"tabs"`
	}
	var state struct {
		Global scope            `json:"global"`
		Cwd    map[string]scope `json:"cwd"`
	}
	if json.Unmarshal(data, &state) != nil {
		return "", true, errors.New("opencode-v2: native UI selection is not settled")
	}
	if len(state.Global.Tabs) > 0 {
		return "", true, errors.New("opencode-v2: close extra native TUI tabs before switching or forking")
	}
	want, err := filepath.EvalSymlinks(ref.WorkspacePath)
	if err != nil {
		return "", true, err
	}
	count := 0
	for cwd, s := range state.Cwd {
		for _, tab := range s.Tabs {
			resolved, err := filepath.EvalSymlinks(cwd)
			if err != nil || resolved != want || !nativeSessionID.MatchString(tab.SessionID) {
				return "", true, errors.New("opencode-v2: native TUI selected another workspace or an invalid conversation")
			}
			count++
			id = tab.SessionID
		}
	}
	if count > 1 {
		return "", true, errors.New("opencode-v2: close extra native TUI tabs before switching or forking")
	}
	return id, true, nil
}

// NativeConversationLoaded proves the native selection belongs to this launch.
func (p *Plugin) NativeConversationLoaded(ctx context.Context, ref ports.SessionRef, id, launch string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	raw, err := opencodeidentity.Decode(domain.HarnessOpenCodeV2, id)
	if err != nil {
		return false, err
	}
	selected, managed, err := nativeUIIdentity(ref, launch)
	return managed && selected != "" && selected == raw, err
}

var _ ports.AgentInterfaceHandoffIdentityProbe = (*Plugin)(nil)

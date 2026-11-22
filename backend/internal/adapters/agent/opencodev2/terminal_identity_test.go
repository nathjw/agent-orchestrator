package opencodev2

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestNativeUIIdentityBelongsToOneWorkspaceAndLaunch(t *testing.T) {
	ref := ports.SessionRef{ID: "session", DataDir: t.TempDir(), WorkspacePath: t.TempDir(), Metadata: map[string]string{ports.MetadataKeyRuntimeLaunchID: "new-launch"}}
	p := New()
	ctx := context.Background()
	encoded := "ao-harness:opencode-v2:" + fixtureParent
	write := func(launch, cwd string, tabs []any) {
		t.Helper()
		root := filepath.Join(terminalStateRoot(ref.DataDir, ref.ID), launch, "opencode/latest/tui")
		if err := os.MkdirAll(root, 0700); err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(map[string]any{"global": map[string]any{"tabs": []any{}}, "cwd": map[string]any{cwd: map[string]any{"tabs": tabs}}})
		if err := os.WriteFile(filepath.Join(root, "tabs.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("old-launch", ref.WorkspacePath, []any{map[string]any{"sessionID": fixtureParent}})
	if ok, err := p.NativeConversationLoaded(ctx, ref, encoded, "new-launch"); err != nil || ok {
		t.Fatal("trusted stale UI state", ok, err)
	}
	write("new-launch", ref.WorkspacePath, []any{map[string]any{"sessionID": fixtureParent}})
	id, ok, err := p.NativeConversationID(ctx, ref, domain.SessionModeTUI, "")
	if err != nil || !ok || id != encoded {
		t.Fatal(id, ok, err)
	}
	if ok, err := p.NativeConversationLoaded(ctx, ref, id, "new-launch"); err != nil || !ok {
		t.Fatal(ok, err)
	}
	write("new-launch", ref.WorkspacePath, []any{map[string]any{"sessionID": fixtureParent}, map[string]any{"sessionID": fixtureParent}})
	if _, _, err := p.NativeConversationID(ctx, ref, domain.SessionModeTUI, ""); err == nil {
		t.Fatal("certified ambiguous native tabs")
	}
	write("new-launch", t.TempDir(), []any{map[string]any{"sessionID": fixtureParent}})
	if _, err := p.NativeConversationLoaded(ctx, ref, id, "new-launch"); err == nil {
		t.Fatal("certified another workspace")
	}
}

func TestTerminalStateScriptPreservesArgvAndRequiresManagedLaunch(t *testing.T) {
	root := t.TempDir()
	binary := fakeBinary(t, "2.1.4")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s\\n' \"$XDG_STATE_HOME\" \"$1\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	literal := "$(touch " + filepath.Join(root, "must-not-exist") + ")"
	argv := withTerminalState([]string{binary, literal}, ports.LaunchConfig{DataDir: root, SessionID: "session"})
	t.Setenv("AO_RUNTIME_LAUNCH_ID", "")
	cmd := exec.CommandContext(context.Background(), argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "AO_RUNTIME_LAUNCH_ID=owned-launch")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	want := filepath.Join(terminalStateRoot(root, "session"), "owned-launch")
	if len(lines) != 2 || lines[0] != want || lines[1] != literal {
		t.Fatalf("argv/environment changed: %q", output)
	}
	if _, err := os.Stat(filepath.Join(root, "must-not-exist")); !os.IsNotExist(err) {
		t.Fatal("interpreted native argument as shell source")
	}
	info, err := os.Stat(want)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatal("launch state not private", err)
	}
	cmd = exec.CommandContext(context.Background(), argv[0], argv[1:]...)
	if err := cmd.Run(); err == nil {
		t.Fatal("accepted missing launch identity")
	}
}

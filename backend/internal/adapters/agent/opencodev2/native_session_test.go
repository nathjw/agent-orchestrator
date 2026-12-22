package opencodev2

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/adapters/chatdriver/opencodeidentity"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const fixtureParent = "ses_dfc367de7ffe79OXDFhKmgtOQs"

func nativeFixture(t *testing.T) (*Plugin, ports.ForkTarget, string, []byte) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture launcher")
	}
	root := t.TempDir()
	src, dst := filepath.Join(root, "source"), filepath.Join(root, "target")
	for _, dir := range []string{src, dst, filepath.Join(root, "store")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	parent := fmt.Sprintf(`{"info":{"id":%q,"location":{"directory":%q}},"messages":[{"id":"msg_dfc367de7ffeAAAAAAAAAAAAAA","type":"user","text":"literal %s"},{"id":"msg_dfc367de7ffeBBBBBBBBBBBBBB","type":"assistant","content":[{"type":"text","text":"keep me"}]},{"id":"msg_dfc367de7ffeCCCCCCCCCCCCCC","type":"idle"}]}`, fixtureParent, src, fixtureParent)
	if err := os.WriteFile(filepath.Join(root, "store", fixtureParent+".json"), []byte(parent), 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "opencode")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexec \"$AO_FIXTURE_BINARY\" -test.run=TestNativeSessionHelper -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "xdg"))
	return &Plugin{nativeBinary: binary}, ports.ForkTarget{SessionID: "independent-child", WorkspacePath: dst, DataDir: filepath.Join(root, "ao"), Env: map[string]string{"AO_FIXTURE_BINARY": testBin, "AO_NATIVE_FIXTURE": root}}, src, []byte(parent)
}

func TestNativeSessionHelper(t *testing.T) {
	root := os.Getenv("AO_NATIVE_FIXTURE")
	if root == "" {
		return
	}
	args := os.Args
	for len(args) > 0 && args[0] != "--" {
		args = args[1:]
	}
	args = args[1:]
	if len(args) < 4 || args[0] != "session" || args[2] != "--standalone" {
		os.Exit(10)
	}
	if filepath.Base(os.Getenv("XDG_DATA_HOME")) != "opencode-v2-home" {
		os.Exit(11)
	}
	switch args[1] {
	case "export":
		data, err := os.ReadFile(filepath.Join(root, "store", args[3]+".json"))
		if os.IsNotExist(err) {
			fmt.Fprintln(os.Stderr, "Session not found: "+args[3])
			os.Exit(1)
		}
		if err != nil {
			os.Exit(12)
		}
		fmt.Print(string(data))
	case "import":
		if len(args) != 6 || args[3] != "--directory" {
			os.Exit(13)
		}
		data, err := os.ReadFile(args[5])
		if err != nil {
			os.Exit(14)
		}
		var doc map[string]any
		if json.Unmarshal(data, &doc) != nil {
			os.Exit(15)
		}
		info := doc["info"].(map[string]any)
		if info["location"].(map[string]any)["directory"] != args[4] {
			os.Exit(16)
		}
		if err := os.WriteFile(filepath.Join(root, "store", info["id"].(string)+".json"), data, 0600); err != nil {
			os.Exit(17)
		}
	default:
		os.Exit(18)
	}
	os.Exit(0)
}

func TestNativeForkCopiesRelocatesAndRetriesWithoutOverwriting(t *testing.T) {
	p, target, src, parent := nativeFixture(t)
	child, err := p.ForkNativeSession(context.Background(), fixtureParent, src, "", target)
	if err != nil {
		t.Fatal(err)
	}
	if child == fixtureParent || !nativeSessionID.MatchString(child) || len(child) != len(fixtureParent) {
		t.Fatalf("invalid child %q", child)
	}
	root := target.Env["AO_NATIVE_FIXTURE"]
	unchanged, err := os.ReadFile(filepath.Join(root, "store", fixtureParent+".json"))
	if err != nil || string(unchanged) != string(parent) {
		t.Fatal("source modified", err)
	}
	again, err := p.ForkNativeSession(context.Background(), fixtureParent, src, "", target)
	if err != nil || child != again {
		t.Fatal("retry failed", again, err)
	}
	data, err := p.exportSession(context.Background(), child, target.WorkspacePath, target.Env)
	if err != nil {
		t.Fatal(err)
	}
	messages := data["messages"].([]any)
	if messages[0].(map[string]any)["text"] != "literal "+fixtureParent {
		t.Fatal("rewrote historical user content")
	}
	messages[1].(map[string]any)["content"] = []any{}
	encoded, _ := json.Marshal(data)
	file := filepath.Join(root, "store", child+".json")
	if err := os.WriteFile(file, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = p.ForkNativeSession(context.Background(), fixtureParent, src, "", target); err == nil {
		t.Fatal("overwrote a diverged native copy")
	}
	after, _ := os.ReadFile(file)
	if string(after) != string(encoded) {
		t.Fatal("modified diverged copy")
	}
	entries, err := os.ReadDir(filepath.Join(target.DataDir, "fork-staging"))
	if err != nil || len(entries) != 0 {
		t.Fatal("private staging retained", err)
	}
}

func TestNativeForkRejectsMissingCutWrongDirectoryAndCancellation(t *testing.T) {
	p, target, src, _ := nativeFixture(t)
	for _, tc := range []struct{ cwd, cut string }{{src, "msg_missing"}, {target.WorkspacePath, ""}} {
		if _, err := p.ForkNativeSession(context.Background(), fixtureParent, tc.cwd, tc.cut, target); err == nil {
			t.Fatal("accepted invalid fork", tc)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.ForkNativeSession(ctx, fixtureParent, src, "", target); err == nil {
		t.Fatal("ignored cancellation")
	}
}

func TestNativeHandoffKeepsMajorIdentityAndProvesDirectory(t *testing.T) {
	p, target, src, _ := nativeFixture(t)
	ctx := context.Background()
	encoded := opencodeidentity.Encode(fixtureParent)
	id, ok, err := p.NativeConversationID(ctx, ports.SessionRef{Metadata: map[string]string{ports.MetadataKeyAgentSessionID: fixtureParent}}, domain.SessionModeTUI, "")
	if err != nil || !ok || id != encoded {
		t.Fatal(id, ok, err)
	}
	if exists, err := p.NativeConversationExists(ctx, ports.SessionRef{WorkspacePath: src}, encoded, target.Env); err != nil || !exists {
		t.Fatal(exists, err)
	}
	if _, err := p.NativeConversationExists(ctx, ports.SessionRef{WorkspacePath: target.WorkspacePath}, encoded, target.Env); err == nil {
		t.Fatal("accepted another workspace")
	}
	for _, wrong := range []string{fixtureParent, "ao-harness:opencode:" + fixtureParent} {
		if _, _, err := p.NativeConversationID(ctx, ports.SessionRef{}, domain.SessionModeChat, wrong); err == nil {
			t.Fatalf("accepted invalid OpenCode chat identity %q", wrong)
		}
	}
	// Ensure a saved encoded handoff id is decoded before reaching the TUI.
	binary := fakeBinary(t, "2.1.4")
	argv, ok, err := New().GetRestoreCommand(ctx, ports.RestoreConfig{Session: ports.SessionRef{Metadata: map[string]string{ports.MetadataKeyAgentSessionID: encoded}}})
	if err != nil || !ok || !strings.Contains(strings.Join(argv, " "), binary+" --standalone --session "+fixtureParent) {
		t.Fatal(argv, ok, err)
	}
}

func TestRelocateNativeExportHonorsCutAndReferences(t *testing.T) {
	source := fixtureParent
	child := "ses_dfc367de7ffeCCCCCCCCCCCCCC"
	cut := "msg_dfc367de7ffeBBBBBBBBBBBBBB"
	data := fmt.Sprintf(`{"info":{"id":%q,"parentID":"old"},"messages":[{"id":%q,"type":"assistant"},{"id":"msg_dfc367de7ffeCCCCCCCCCCCCCC","type":"user","text":"future"}]}`, source, cut)
	var doc map[string]any
	if err := json.Unmarshal([]byte(data), &doc); err != nil {
		t.Fatal(err)
	}
	if err := relocateExport(doc, source, child, "/fork", cut); err != nil {
		t.Fatal(err)
	}
	messages := doc["messages"].([]any)
	if len(messages) != 1 || messages[0].(map[string]any)["id"] == cut {
		t.Fatal("cut or independent ids missing")
	}
	if _, ok := doc["info"].(map[string]any)["parentID"]; ok {
		t.Fatal("inherited source parent")
	}
	if !reflect.DeepEqual(doc["info"].(map[string]any)["location"], map[string]any{"directory": "/fork"}) {
		t.Fatal(doc)
	}
}

func TestNativeCurrentForkAllowsSettingsAfterIdleButRejectsPendingUser(t *testing.T) {
	p, target, src, parent := nativeFixture(t)
	var doc map[string]any
	if err := json.Unmarshal(parent, &doc); err != nil {
		t.Fatal(err)
	}
	messages := doc["messages"].([]any)
	messages = append(messages, map[string]any{"id": "msg_dfc367de7ffeDDDDDDDDDDDDDD", "type": "model-switched"})
	doc["messages"] = messages
	write := func() {
		t.Helper()
		data, _ := json.Marshal(doc)
		if err := os.WriteFile(filepath.Join(target.Env["AO_NATIVE_FIXTURE"], "store", fixtureParent+".json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if _, err := p.ForkNativeSession(context.Background(), fixtureParent, src, "", target); err != nil {
		t.Fatal("idle settings prevented fork", err)
	}
	doc["messages"] = append(messages, map[string]any{"id": "msg_dfc367de7ffeEEEEEEEEEEEEEE", "type": "user", "text": "still running"})
	write()
	target.SessionID = "another-child"
	if _, err := p.ForkNativeSession(context.Background(), fixtureParent, src, "", target); err == nil {
		t.Fatal("copied an unsettled native turn")
	}
}

func TestNativeReplyCutRetainsSettlementAndExcludesFutureUser(t *testing.T) {
	cut := "msg_dfc367de7ffeBBBBBBBBBBBBBB"
	doc := map[string]any{"info": map[string]any{"id": fixtureParent}, "messages": []any{
		map[string]any{"id": cut, "type": "assistant"},
		map[string]any{"id": "msg_dfc367de7ffeCCCCCCCCCCCCCC", "type": "idle"},
		map[string]any{"id": "msg_dfc367de7ffeDDDDDDDDDDDDDD", "type": "user", "text": "future"},
	}}
	if err := relocateExport(doc, fixtureParent, "ses_dfc367de7ffeCCCCCCCCCCCCCC", "/fork", cut); err != nil {
		t.Fatal(err)
	}
	messages := doc["messages"].([]any)
	if len(messages) != 2 || messages[1].(map[string]any)["type"] != "idle" {
		t.Fatal("lost selected native settlement", messages)
	}
}

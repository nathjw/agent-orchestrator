package deepseekharness

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestTransferBundleImmutable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bundle.json")
	if err := publishTransferBundle(path, []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := publishTransferBundle(path, []byte("original")); err != nil {
		t.Fatal(err)
	}
	if err := publishTransferBundle(path, []byte("different")); err == nil {
		t.Fatal("overwrote operation")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "original" {
		t.Fatal("source changed")
	}
}

func TestNativeConversationTransferInstalled(t *testing.T) {
	if os.Getenv("AO_TEST_DSH_NATIVE_TRANSFER") != "1" {
		t.Skip("opt in to installed DSH contract test")
	}
	binary, err := exec.LookPath("dsh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	home := filepath.Join(root, "dsh")
	if err = os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("synthetic Claude provenance\n")
	sum := sha256.Sum256(raw)
	content := "early-CEDAR" + strings.Repeat("history ", 10000) + "middle-OTTER" + strings.Repeat("tail ", 10000) + "late-VIOLET"
	fixture := ports.ConversationExport{Version: 1, Harness: domain.HarnessClaudeCode, NativeID: "source", Workspace: root, AccountRoot: filepath.Join(root, "claude"), RawSource: raw, Digest: hex.EncodeToString(sum[:]), Messages: []ports.TransferMessage{
		{ID: "user", Role: "user", Timestamp: "2026-12-09T00:00:00Z", Blocks: []ports.TransferBlock{{Type: "text", Text: content}}},
		{ID: "call", Role: "assistant", Timestamp: "2026-12-09T00:00:01Z", Blocks: []ports.TransferBlock{{Type: "tool_use", ID: "call1", Name: "Read", Input: []byte(`{"file_path":"fixture"}`)}}},
		{ID: "result", Role: "user", Timestamp: "2026-12-09T00:00:02Z", Blocks: []ports.TransferBlock{{Type: "tool_result", ID: "call1", Text: "tool-QUARTZ" + strings.Repeat("result ", 2000)}}},
		{ID: "final", Role: "assistant", Timestamp: "2026-12-09T00:00:03Z", Blocks: []ports.TransferBlock{{Type: "text", Text: "final historical reply"}}},
	}}
	p := &Plugin{resolvedBinary: binary}
	req := ports.ConversationSeedRequest{OperationID: "op", Export: fixture, Target: ports.ChatStartConfig{SessionID: "task", DataDir: root, WorkspacePath: root, Model: `["local","fixture"]`, Env: map[string]string{"DSH_HOME": home}}}
	seed, err := p.ImportConversation(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if seed.Messages != 4 {
		t.Fatalf("messages=%d", seed.Messages)
	}
	retry, err := p.ImportConversation(context.Background(), req)
	if err != nil || retry != seed {
		t.Fatalf("retry changed: %+v %v", retry, err)
	}
	snapshot, err := p.ReadNativeSession(context.Background(), seed.NativeID, root, root, req.Target.Env)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Projection == nil || len(snapshot.Projection.Messages) != 4 || !strings.Contains(string(snapshot.Projection.Messages[0]), content) {
		t.Fatal("projection lost long text")
	}
	req.Target.Model = "changed"
	if _, err = p.ImportConversation(context.Background(), req); err == nil {
		t.Fatal("conflicting retry accepted")
	}
}

func TestNativeConversationTransferCrashBoundaries(t *testing.T) {
	if os.Getenv("AO_TEST_DSH_NATIVE_TRANSFER") != "1" {
		t.Skip("opt in to installed DSH contract test")
	}
	binary, err := exec.LookPath("dsh")
	if err != nil {
		t.Fatal(err)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	output, err := exec.CommandContext(t.Context(), node, "transfer_import_test.mjs", binary).CombinedOutput()
	if err != nil {
		t.Fatalf("native persistence crash boundaries: %v\n%s", err, output)
	}
	t.Log(string(output))
}

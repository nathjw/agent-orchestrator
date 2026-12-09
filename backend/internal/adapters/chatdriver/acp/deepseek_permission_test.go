package acp

import (
	"context"
	"testing"

	acpsdk "github.com/coder/acp-go-sdk"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestDeepSeekPermissionUsesOnlyCorrelatedToolMetadata(t *testing.T) {
	var seen acpsdk.ToolCallUpdate
	conv := &conversation{harness: domain.HarnessDeepSeek, tools: map[string]*toolState{
		"known": {title: "bash", kind: acpsdk.ToolKindExecute, rawInput: map[string]any{"command": "ao review ls worker --json"}},
	}, permissionFor: func(_ ports.PermissionMode, req acpsdk.RequestPermissionRequest) (acpsdk.PermissionOptionId, bool) {
		seen = req.ToolCall
		return "allow", true
	}}
	request := acpsdk.RequestPermissionRequest{ToolCall: acpsdk.ToolCallUpdate{ToolCallId: "known"}, Options: []acpsdk.PermissionOption{{OptionId: "allow", Kind: acpsdk.PermissionOptionKindAllowOnce}}}
	if _, err := conv.RequestPermission(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if seen.Title == nil || *seen.Title != "bash" || seen.RawInput == nil {
		t.Fatalf("missing correlated metadata: %+v", seen)
	}
	request.ToolCall.Title = acpsdk.Ptr("write_file")
	request.ToolCall.RawInput = map[string]any{"path": "file"}
	if _, err := conv.RequestPermission(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if *seen.Title != "write_file" || seen.RawInput.(map[string]any)["path"] != "file" {
		t.Fatal("explicit permission metadata overwritten")
	}
	request.ToolCall = acpsdk.ToolCallUpdate{ToolCallId: "unknown"}
	if _, err := conv.RequestPermission(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if seen.Title != nil || seen.RawInput != nil {
		t.Fatal("unknown request borrowed another tool's authority")
	}
}

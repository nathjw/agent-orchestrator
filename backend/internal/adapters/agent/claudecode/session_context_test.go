package claudecode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeContextTrace(t *testing.T, records ...map[string]any) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	var data strings.Builder
	for _, record := range records {
		if record["sessionId"] == nil {
			record["sessionId"] = "native"
		}
		encoded, err := json.Marshal(record)
		if err != nil {
			t.Fatal(err)
		}
		data.Write(encoded)
		data.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(data.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClaudeContextReconstructsLatestRequestWithoutAuxiliaryOrOtherSessionData(t *testing.T) {
	path := writeContextTrace(t,
		map[string]any{"type": "api-request-shape", "shapeHash": "shape", "shape": map[string]any{"system": []any{map[string]any{"type": "text", "text": "Native system rules"}}, "tools": []any{map[string]any{"name": "Read", "input_schema": map[string]any{"type": "object"}}}}},
		map[string]any{"type": "api-request-blob", "hash": "user", "message": map[string]any{"role": "user", "content": "Retained request"}},
		map[string]any{"type": "api-request", "querySource": "sdk", "shapeHash": "shape", "keep": 0, "tail": []string{"user"}},
		map[string]any{"type": "api-request-blob", "hash": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "thinking", "thinking": "private thought"}, map[string]any{"type": "text", "text": "Visible result"}, map[string]any{"type": "image", "source": map[string]any{"data": "opaque-secret-bytes"}}}}},
		map[string]any{"type": "api-request", "querySource": "sdk", "shapeHash": "shape", "keep": 1, "tail": []string{"assistant"}, "timestamp": "2026-11-25T10:00:00Z", "params": map[string]any{"model": "claude-opus-5-5"}},
		map[string]any{"type": "api-request", "querySource": "conversation_title", "keep": 0, "tail": []string{"auxiliary"}},
		map[string]any{"type": "api-request", "sessionId": "someone-else", "querySource": "sdk", "keep": 0, "tail": []string{"foreign"}},
	)
	out, err := readClaudeContext(t.Context(), path, "native")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Complete || out.ModelID != "claude-opus-5-5" || out.ObservedAt.IsZero() || len(out.Sources) != 4 {
		t.Fatal(out)
	}
	encoded, _ := json.Marshal(out)
	for _, wanted := range []string{"Native system rules", "Retained request", "Visible result", "Read"} {
		if !strings.Contains(string(encoded), wanted) {
			t.Fatal("missing retained source", wanted)
		}
	}
	for _, forbidden := range []string{"private thought", "opaque-secret-bytes", "foreign", "auxiliary"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("exposed omitted or unrelated context", forbidden)
		}
	}
}

func TestClaudeContextMarksMissingReferencesAndHonorsCancellation(t *testing.T) {
	path := writeContextTrace(t, map[string]any{"type": "api-request", "querySource": "sdk", "shapeHash": "gone", "keep": 7, "tail": []string{"missing"}})
	out, err := readClaudeContext(t.Context(), path, "native")
	if err != nil || out.Complete || len(out.Warnings) < 2 {
		t.Fatal(out, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readClaudeContext(ctx, path, "native"); !errors.Is(err, context.Canceled) {
		t.Fatal("did not cancel bounded read", err)
	}
	out, err = readClaudeContext(t.Context(), path, "unrelated")
	if err != nil || out.Source != "unavailable" || out.Complete {
		t.Fatal(out, err)
	}
}

func TestClaudeContextResolvesOrdinaryMessagesWithCanonicalBlockHashes(t *testing.T) {
	// Hashes were computed independently from canonical sorted JSON. Native
	// transcripts retain assistant blocks individually, but reference one message.
	path := writeContextTrace(t,
		map[string]any{"type": "api-request-shape", "shapeHash": "shape", "shape": map[string]any{"system": "System"}},
		map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "Retained <user> & text"}},
		map[string]any{"type": "assistant", "apiBlockIndex": 0, "message": map[string]any{"id": "msg_1", "role": "assistant", "content": []any{map[string]any{"type": "thinking", "thinking": "omit me"}}}},
		map[string]any{"type": "assistant", "apiBlockIndex": 1, "message": map[string]any{"id": "msg_1", "role": "assistant", "content": []any{map[string]any{"type": "text", "text": "Grouped reply"}}}},
		map[string]any{"type": "api-request", "querySource": "sdk", "shapeHash": "shape", "keep": 0, "tail": []string{"54bd906dd99f3a7a6b0da59eb46d7b9d0d288e902efbc6376441487b61a479bb", "53faff17c38d48ed4b6a403460a964880145096a7ee6bd0b8b133bc44e7afa6b"}},
	)
	out, err := readClaudeContext(t.Context(), path, "native")
	if err != nil || !out.Complete {
		t.Fatalf("reconstruct native message groups: %+v %v", out, err)
	}
	encoded, _ := json.Marshal(out)
	if !strings.Contains(string(encoded), "Grouped reply") || !strings.Contains(string(encoded), "Retained") || strings.Contains(string(encoded), "omit me") {
		t.Fatalf("native group content missing or thinking exposed: %s", encoded)
	}
}

func TestClaudeContextNativeIntegration(t *testing.T) {
	path, id := os.Getenv("AO_TEST_CLAUDE_CONTEXT_FILE"), os.Getenv("AO_TEST_CLAUDE_CONTEXT_ID")
	if path == "" || id == "" {
		t.Skip("set explicit native transcript/id for read-only ASB integration")
	}
	out, err := readClaudeContext(t.Context(), path, id)
	if err != nil || !out.Complete || len(out.Sources) < 3 || out.ObservedAt.IsZero() {
		t.Fatalf("native reconstruction: source=%s complete=%v sections=%d warnings=%v error=%v", out.Source, out.Complete, len(out.Sources), out.Warnings, err)
	}
	bytes := int64(0)
	for _, source := range out.Sources {
		bytes += source.Bytes
	}
	t.Logf("Native context reconstructed: model=%s sections=%d textBytes=%d complete=%v", out.ModelID, len(out.Sources), bytes, out.Complete)
}

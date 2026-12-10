package claudecode

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func transferFixture(t *testing.T, records ...map[string]any) []byte {
	t.Helper()
	var out []byte
	for _, r := range records {
		r["sessionId"] = "native"
		r["cwd"] = "/workspace"
		r["timestamp"] = "2026-12-09T01:00:00Z"
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, raw...)
		out = append(out, '\n')
	}
	return out
}
func transferMsg(id, parent, role string, content any, stop string) map[string]any {
	return map[string]any{"type": role, "uuid": id, "parentUuid": parent, "message": map[string]any{"id": id, "role": role, "content": content, "stop_reason": stop}}
}
func exportFixture(raw []byte) (ports.ConversationExport, error) {
	return exportClaudeLineage(context.Background(), raw, ports.ConversationExportRequest{NativeSessionRef: ports.NativeSessionRef{NativeSessionID: "native", ConfigDir: "/account"}, Workspace: "/workspace"})
}

func TestConversationExportPreservesBookkeeping(t *testing.T) {
	user := transferFixture(t, transferMsg("u", "", "user", "question", ""))
	assistant := transferFixture(t, transferMsg("a", "u", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"))
	conversation := append(bytes.Clone(user), assistant...)
	want, err := exportFixture(conversation)
	if err != nil {
		t.Fatal(err)
	}
	// Native bookkeeping is not a lineage node, even when it carries a UUID.
	for _, bookkeeping := range []struct {
		name    string
		initial string
		updated string
	}{
		{"session-owner", `{"type":"session-owner","accountUuid":"account-one","organizationUuid":"org-one","sessionId":"native"}`, `{"type":"session-owner","accountUuid":"account-two","organizationUuid":"org-one","sessionId":"native"}`},
		{"atis-latch", `{"type":"atis-latch","atis":"fixture-one","sessionId":"native"}`, `{"type":"atis-latch","atis":"fixture-two","sessionId":"native"}`},
		{"tools-used", `{"type":"tools-used","tools":["Read"],"sessionId":"native"}`, `{"type":"tools-used","tools":["Read","Bash"],"sessionId":"native","uuid":"inventory"}`},
		{"cost-state", `{"type":"cost-state","sessionId":"native","totalCostUSD":1,"modelUsage":{}}`, `{"type":"cost-state","sessionId":"native","totalCostUSD":2,"totalAPIDuration":100,"modelUsage":{"claude":{"inputTokens":100,"outputTokens":50}}}`},
	} {
		owner := []byte(bookkeeping.initial + "\n")
		updatedOwner := []byte(bookkeeping.updated + "\n")
		for _, tc := range []struct {
			name  string
			parts [][]byte
		}{
			{"before", [][]byte{owner, conversation}},
			{"between", [][]byte{user, owner, assistant}},
			{"after", [][]byte{conversation, owner}},
			{"repeated", [][]byte{owner, user, owner, assistant, updatedOwner}},
		} {
			t.Run(bookkeeping.name+"/"+tc.name, func(t *testing.T) {
				raw := bytes.Join(tc.parts, nil)
				out, err := exportFixture(raw)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(out.Messages, want.Messages) || out.Leaf != want.Leaf || !reflect.DeepEqual(out.Provenance, want.Provenance) {
					t.Fatal("native bookkeeping changed the exported conversation or active lineage")
				}
				sum := sha256.Sum256(raw)
				if !bytes.Equal(out.RawSource, raw) || out.Digest != hex.EncodeToString(sum[:]) || out.Digest == want.Digest {
					t.Fatal("native bookkeeping was not retained in raw provenance and its digest")
				}
			})
		}
	}
}

func TestConversationExportPreservesLongLineageAndTools(t *testing.T) {
	text := "early-CEDAR" + strings.Repeat("retained text ", 5000) + "middle-OTTER" + strings.Repeat("remaining text ", 5000) + "late-VIOLET"
	records := []map[string]any{transferMsg("u0", "", "user", text, "")}
	parent := "u0"
	for i := range 30 {
		id := string(rune('A' + i))
		records = append(records, transferMsg("a"+id, parent, "assistant", []map[string]any{{"type": "text", "text": "reply " + id}}, "end_turn"))
		records = append(records, transferMsg("u"+id, "a"+id, "user", "followup "+id, ""))
		parent = "u" + id
	}
	records = append(records, transferMsg("call", parent, "assistant", []map[string]any{{"type": "text", "text": "Reading now"}, {"type": "tool_use", "id": "tool1", "name": "Read", "input": map[string]any{"file_path": "fixture.txt"}}}, "tool_use"))
	records = append(records, transferMsg("result", "call", "user", []map[string]any{{"type": "tool_result", "tool_use_id": "tool1", "content": "tool-QUARTZ", "is_error": true}}, ""))
	records = append(records, transferMsg("final", "result", "assistant", []map[string]any{{"type": "text", "text": "final response after the last request"}}, "end_turn"))
	raw := transferFixture(t, records...)
	out, err := exportFixture(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Messages) != 64 || out.Messages[0].Blocks[0].Text != text || string(out.RawSource) != string(raw) {
		t.Fatal("history was clipped or changed")
	}
	if got := out.Messages[62].Blocks[0]; got.Text != "tool-QUARTZ" || !got.IsError || got.ID != "tool1" {
		t.Fatalf("tool result changed: %+v", got)
	}
	if out.Messages[63].Blocks[0].Text != "final response after the last request" {
		t.Fatal("settled tail lost")
	}
}
func TestConversationExportActiveBranchAndGroupedBlocks(t *testing.T) {
	a := transferMsg("a1", "u", "assistant", []map[string]any{{"type": "text", "text": "first"}}, "")
	a["message"].(map[string]any)["id"] = "group"
	a["apiBlockIndex"] = 0
	b := transferMsg("a2", "a1", "assistant", []map[string]any{{"type": "text", "text": "second"}}, "end_turn")
	b["message"].(map[string]any)["id"] = "group"
	b["apiBlockIndex"] = 1
	out, err := exportFixture(transferFixture(t, transferMsg("u", "", "user", "question", ""), transferMsg("abandoned", "u", "assistant", []map[string]any{{"type": "text", "text": "abandoned"}}, "end_turn"), a, b))
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Messages) != 2 || len(out.Messages[1].Blocks) != 2 || out.Messages[1].Blocks[1].Text != "second" {
		t.Fatalf("incorrect grouping: %+v", out.Messages)
	}
}
func TestConversationExportRefusesLoss(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func([]map[string]any) []map[string]any
		want   string
	}{
		{"missing ancestry", func(r []map[string]any) []map[string]any { r[0]["parentUuid"] = "missing"; return r }, "missing ancestor"},
		{"reasoning", func(r []map[string]any) []map[string]any {
			r[1]["message"].(map[string]any)["content"] = []map[string]any{{"type": "thinking", "thinking": "opaque"}}
			return r
		}, "unsupported"},
		{"image", func(r []map[string]any) []map[string]any {
			r[0]["message"].(map[string]any)["content"] = []map[string]any{{"type": "image", "source": map[string]any{"type": "base64"}}}
			return r
		}, "unsupported"},
		{"open turn", func(r []map[string]any) []map[string]any {
			r[1]["message"].(map[string]any)["stop_reason"] = nil
			return r
		}, "settled"},
		{"external tool output", func(r []map[string]any) []map[string]any {
			r[0]["message"].(map[string]any)["content"] = []map[string]any{{"type": "tool_result", "tool_use_id": "old", "content": "<persisted-output>external file</persisted-output>"}}
			return r
		}, "external persisted"},
		{"unpaired result", func(r []map[string]any) []map[string]any {
			r[0]["message"].(map[string]any)["content"] = []map[string]any{{"type": "tool_result", "tool_use_id": "missing", "content": "result"}}
			return r
		}, "unpaired"},
		{"duplicate conflict", func(r []map[string]any) []map[string]any {
			return append(r, transferMsg("a", "u", "assistant", []map[string]any{{"type": "text", "text": "different"}}, "end_turn"))
		}, "conflicting duplicate"},
		{"unknown record", func(r []map[string]any) []map[string]any {
			return append(r, map[string]any{"type": "future-semantic-record"})
		}, "unsupported record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := []map[string]any{transferMsg("u", "", "user", "question", ""), transferMsg("a", "u", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn")}
			_, err := exportFixture(transferFixture(t, tc.change(records)...))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
}

func TestConversationExportCompactionRequiresRetainedAncestry(t *testing.T) {
	for _, retained := range []bool{true, false} {
		t.Run(map[bool]string{true: "retained", false: "missing"}[retained], func(t *testing.T) {
			records := []map[string]any{transferMsg("u", "", "user", "original fact", ""), transferMsg("a", "u", "assistant", []map[string]any{{"type": "text", "text": "original answer"}}, "end_turn")}
			boundary := map[string]any{"type": "system", "subtype": "compact_boundary", "uuid": "compact"}
			if retained {
				boundary["logicalParentUuid"] = "a"
			}
			summary := transferMsg("summary", "compact", "user", "summary retained only as provenance", "")
			summary["isCompactSummary"] = true
			records = append(records, boundary, summary, transferMsg("next", "summary", "user", "followup", ""), transferMsg("end", "next", "assistant", []map[string]any{{"type": "text", "text": "final"}}, "end_turn"))
			out, err := exportFixture(transferFixture(t, records...))
			if !retained {
				if err == nil {
					t.Fatal("missing compaction lineage accepted")
				}
				return
			}
			if err != nil || len(out.Messages) != 4 || out.Messages[0].Blocks[0].Text != "original fact" || len(out.Provenance) != 2 {
				t.Fatalf("retained ancestry changed: %+v %v", out, err)
			}
		})
	}
}

func TestConversationExportReportsAllUnsupportedContent(t *testing.T) {
	records := []map[string]any{
		{"type": "future-record"},
		transferMsg("u", "", "user", []map[string]any{
			{"type": "image", "source": "private-image"},
			{"type": "tool_result", "tool_use_id": "tool", "content": []map[string]any{
				{"type": "text", "text": "<persisted-output>private-path</persisted-output>"},
				{"type": "audio", "data": "private-audio"},
				{"type": "tool_use", "id": "nested", "name": "Read", "input": map[string]any{}},
			}},
		}, ""),
		transferMsg("a", "u", "assistant", []map[string]any{
			{"type": "thinking", "thinking": "private-reasoning"},
			{"type": "text", "text": "private-message", "z_extra": "private-field", "a_extra": "private-field"},
			{"type": "tool_use", "id": "tool", "name": "Read", "input": "private-argument"},
		}, "end_turn"),
		{"type": "system", "subtype": "future-system", "uuid": "s", "parentUuid": "a"},
		{"type": "attachment", "uuid": "attachment", "parentUuid": "s"},
		{"type": "future-record"},
		{"type": "private-sidechain", "isSidechain": true},
	}
	raw := transferFixture(t, records...)
	_, err := exportFixture(raw)
	if err == nil {
		t.Fatal("unsupported source accepted")
	}
	for _, want := range []string{
		`unsupported record type "future-record" (first record 1; 2 occurrence(s))`,
		`unsupported semantic block "image"`,
		`unsupported semantic block "thinking"`,
		`unsupported semantic block "audio"`,
		`unsupported tool result block "tool_use"`,
		`unsupported text block field "a_extra"`,
		`unsupported text block field "z_extra"`,
		`tool arguments must be an object`,
		`external persisted tool output is unsupported`,
		`unsupported system record "future-system"`,
		`unsupported attachment record`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q from %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "private-") {
		t.Fatalf("diagnostics disclosed source payload or sidechain: %v", err)
	}
	// Map iteration must not change diagnostic ordering.
	for range 5 {
		_, repeated := exportFixture(raw)
		if repeated.Error() != err.Error() {
			t.Fatal("diagnostics are not deterministic")
		}
	}
}

func TestConversationExportFailureScanContinuesAfterMalformedRecord(t *testing.T) {
	raw := []byte("{invalid\n" + `{"type":"first-unknown"}` + "\n{invalid\n" + `{"type":"last-unknown"}` + "\n")
	_, err := exportFixture(raw)
	for _, want := range []string{"malformed record 1", "malformed record (first record 1; 2 occurrence(s))", `"first-unknown"`, `"last-unknown"`} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q from %v", want, err)
		}
	}
}

func TestConversationExportSuccessfulLineageIgnoresInactiveUnsupportedContent(t *testing.T) {
	raw := transferFixture(t,
		transferMsg("u", "", "user", "question", ""),
		transferMsg("inactive", "u", "assistant", []map[string]any{{"type": "thinking", "thinking": "private"}}, "end_turn"),
		transferMsg("active", "u", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"),
		map[string]any{"type": "unknown-sidechain", "isSidechain": true},
	)
	out, err := exportFixture(raw)
	if err != nil || len(out.Messages) != 2 || out.Leaf != "active" {
		t.Fatalf("diagnostic scan changed successful admission: leaf=%s err=%v", out.Leaf, err)
	}
	// Once any refusal occurs, the scan includes inactive parent branches too.
	_, err = exportFixture(append(raw, []byte(`{"type":"future-record"}`+"\n")...))
	if err == nil || !strings.Contains(err.Error(), `unsupported semantic block "thinking"`) {
		t.Fatalf("failure scan missed inactive source content: %v", err)
	}
}

func TestConversationExportScanReportsIncomplete(t *testing.T) {
	t.Run("record limit", func(t *testing.T) {
		raw := []byte(`{"type":"before-limit"}` + "\n" + strings.Repeat("x", transferRecordLimit) + "\n" + `{"type":"after-limit"}` + "\n")
		got := scanClaudeTransferFailures(context.Background(), raw)
		if !strings.Contains(got, "before-limit") || !strings.Contains(got, "Scan incomplete: record read limit reached") || strings.Contains(got, "after-limit") {
			t.Fatalf("incorrect partial scan: %s", got)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		got := scanClaudeTransferFailures(ctx, []byte("{}\n"))
		if !strings.Contains(got, "Scan incomplete: cancelled") {
			t.Fatalf("incorrect cancelled scan: %s", got)
		}
	})
}

func TestConversationExportPreservesToolResultTextBlocks(t *testing.T) {
	out, err := exportFixture(transferFixture(t,
		transferMsg("u", "", "user", "question", ""),
		transferMsg("call", "u", "assistant", []map[string]any{{"type": "tool_use", "id": "tool", "name": "Read", "input": map[string]any{"path": "fixture.txt"}}}, "tool_use"),
		transferMsg("result", "call", "user", []map[string]any{{"type": "tool_result", "tool_use_id": "tool", "is_error": true, "content": []map[string]any{{"type": "text", "text": "first"}, {"type": "text", "text": "second"}}}}, ""),
		transferMsg("final", "result", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"),
	))
	if err != nil {
		t.Fatal(err)
	}
	want := ports.TransferBlock{Type: "tool_result", ID: "tool", IsError: true, Content: []ports.TransferText{{Type: "text", Text: "first"}, {Type: "text", Text: "second"}}}
	if len(out.Messages) != 4 || !reflect.DeepEqual(out.Messages[2].Blocks, []ports.TransferBlock{want}) {
		t.Fatalf("tool result changed: %+v", out.Messages)
	}
}

func TestConversationExportDirectToolCaller(t *testing.T) {
	call := map[string]any{"type": "tool_use", "id": "tool", "name": "Read", "input": map[string]any{"path": "fixture.txt"}}
	records := []map[string]any{
		transferMsg("u", "", "user", "question", ""),
		transferMsg("call", "u", "assistant", []map[string]any{call}, "tool_use"),
		transferMsg("result", "call", "user", []map[string]any{{"type": "tool_result", "tool_use_id": "tool", "content": "file contents"}}, ""),
		transferMsg("final", "result", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"),
	}
	want, err := exportFixture(transferFixture(t, records...))
	if err != nil {
		t.Fatal(err)
	}
	call["caller"] = map[string]any{"type": "direct"}
	raw := transferFixture(t, records...)
	out, err := exportFixture(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Messages, want.Messages) || out.Leaf != want.Leaf {
		t.Fatal("direct caller changed historical tool exchange")
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(out.RawSource, raw) || out.Digest != hex.EncodeToString(sum[:]) || out.Digest == want.Digest {
		t.Fatal("caller metadata was not retained in raw provenance")
	}
	for _, tc := range []struct {
		name   string
		caller any
	}{
		{"server tool", map[string]any{"type": "code_execution_20250825", "tool_id": "private-server-id"}},
		{"direct extension", map[string]any{"type": "direct", "extra": "private-field"}},
		{"unknown type", map[string]any{"type": "private-unknown"}},
		{"missing type", map[string]any{}},
		{"null", nil},
		{"string", "private-string"},
		{"array", []any{map[string]any{"type": "direct"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call["caller"] = tc.caller
			_, err := exportFixture(transferFixture(t, records...))
			if err == nil || !strings.Contains(err.Error(), "unsupported tool_use caller") || strings.Contains(err.Error(), "private-") {
				t.Fatalf("unsupported caller not safely refused: %v", err)
			}
		})
	}
}

func TestConversationExportAttachmentDiagnosticsNameSubtypes(t *testing.T) {
	records := []map[string]any{
		transferMsg("u", "", "user", "question", ""),
		{"type": "attachment", "uuid": "context", "parentUuid": "u", "attachment": map[string]any{"type": "hook_additional_context", "content": "private-hook"}},
		{"type": "attachment", "uuid": "file", "parentUuid": "context", "attachment": map[string]any{"type": "file", "content": "private-file"}},
		transferMsg("final", "file", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"),
	}
	_, err := exportFixture(transferFixture(t, records...))
	for _, want := range []string{
		`unsupported attachment record "hook_additional_context" at record context`,
		`unsupported attachment record "hook_additional_context" (first record 2; 1 occurrence(s))`,
		`unsupported attachment record "file" (first record 3; 1 occurrence(s))`,
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("missing %q from %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "private-") {
		t.Fatalf("attachment payload disclosed: %v", err)
	}
}

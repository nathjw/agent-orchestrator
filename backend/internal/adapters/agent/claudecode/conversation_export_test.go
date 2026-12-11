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
		{"mode", `{"type":"mode","mode":"normal","sessionId":"native"}`, `{"type":"mode","mode":"coordinator","sessionId":"native","uuid":"mode-setting"}`},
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
				if scan := scanClaudeTransferFailures(context.Background(), raw); !strings.HasSuffix(scan, "0 distinct finding(s).") {
					t.Fatalf("bookkeeping incorrectly reported: %s", scan)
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
			r[1]["message"].(map[string]any)["content"] = []map[string]any{{"type": "redacted_thinking", "data": "opaque"}}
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
			{"type": "redacted_thinking", "data": "private-reasoning"},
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
		`unsupported semantic block "redacted_thinking"`,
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
		transferMsg("inactive", "u", "assistant", []map[string]any{{"type": "redacted_thinking", "data": "private"}}, "end_turn"),
		transferMsg("active", "u", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"),
		map[string]any{"type": "unknown-sidechain", "isSidechain": true},
	)
	out, err := exportFixture(raw)
	if err != nil || len(out.Messages) != 2 || out.Leaf != "active" {
		t.Fatalf("diagnostic scan changed successful admission: leaf=%s err=%v", out.Leaf, err)
	}
	// Once any refusal occurs, the scan includes inactive parent branches too.
	_, err = exportFixture(append(raw, []byte(`{"type":"future-record"}`+"\n")...))
	if err == nil || !strings.Contains(err.Error(), `unsupported semantic block "redacted_thinking"`) {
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

func TestConversationExportContextAttachmentsAndThinking(t *testing.T) {
	kinds := []string{"environment", "model", "deferred_tools_delta", "agent_listing_delta", "mcp_instructions_delta", "skill_listing", "auto_mode", "instructions", "session_context", "date", "credential_org", "prompt_snapshot", "remote_session_change", "deferred_tools_record"}
	var records []map[string]any
	parent := ""
	for _, kind := range kinds {
		records = append(records, map[string]any{"type": "attachment", "uuid": kind, "parentUuid": parent, "attachment": map[string]any{"type": kind, "content": "source-only-" + kind}})
		parent = kind
	}
	records = append(records, transferMsg("u", parent, "user", "question", ""))
	thinking := "retained-THOUGHT " + strings.Repeat("historical reasoning ", 5000)
	a := transferMsg("a1", "u", "assistant", []map[string]any{{"type": "thinking", "thinking": thinking, "signature": "source-only-signature"}}, "")
	a["message"].(map[string]any)["id"] = "group"
	a["apiBlockIndex"] = 0
	b := transferMsg("a2", "middle", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn")
	b["message"].(map[string]any)["id"] = "group"
	b["apiBlockIndex"] = 1
	records = append(records, a,
		map[string]any{"type": "attachment", "uuid": "middle", "parentUuid": "a1", "attachment": map[string]any{"type": "prompt_snapshot", "systemPrompt": []string{"source-only-prompt"}}}, b,
		map[string]any{"type": "attachment", "uuid": "tail", "parentUuid": "a2", "attachment": map[string]any{"type": "model", "model": "source-only-model"}},
	)
	raw := transferFixture(t, records...)
	out, err := exportFixture(raw)
	if err != nil {
		t.Fatal(err)
	}
	if out.Leaf != "tail" || len(out.Messages) != 2 || !reflect.DeepEqual(out.Provenance, append(kinds, "middle", "tail")) {
		t.Fatal("context attachments changed the message sequence or lost lineage provenance")
	}
	want := []ports.TransferBlock{{Type: "text", Text: "[Historical Claude thinking]\n" + thinking}, {Type: "text", Text: "reply"}}
	if !reflect.DeepEqual(out.Messages[1].Blocks, want) || !reflect.DeepEqual(out.Messages[1].RecordIDs, []string{"a1", "a2"}) {
		t.Fatal("thinking/text block grouping or content changed")
	}
	messages, _ := json.Marshal(out.Messages)
	if bytes.Contains(messages, []byte("source-only-")) {
		t.Fatal("source prompt/configuration/signature became destination messages")
	}
	sum := sha256.Sum256(raw)
	if !bytes.Equal(out.RawSource, raw) || out.Digest != hex.EncodeToString(sum[:]) {
		t.Fatal("source attachment payload or signature lost from private provenance")
	}
	if scan := scanClaudeTransferFailures(context.Background(), raw); !strings.HasSuffix(scan, "0 distinct finding(s).") {
		t.Fatalf("scan disagrees with admission: %s", scan)
	}
	for _, tc := range []struct {
		name string
		edit func()
		want string
	}{
		{"missing ancestry", func() { records[0]["parentUuid"] = "missing" }, "missing ancestor"},
		{"unknown attachment", func() { records[0]["attachment"] = map[string]any{"type": "future-context"} }, "unsupported attachment record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := records[0]
			copy := make(map[string]any)
			for k, v := range original {
				copy[k] = v
			}
			defer func() { records[0] = copy }()
			tc.edit()
			if _, err := exportFixture(transferFixture(t, records...)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want %s, got %v", tc.want, err)
			}
		})
	}
	// Even a provenance-only tail must belong to the selected native session.
	tail := records[len(records)-1]
	tail["sessionId"] = "foreign"
	foreign, _ := json.Marshal(tail)
	at := bytes.LastIndex(raw[:len(raw)-1], []byte{'\n'}) + 1
	if _, err := exportFixture(append(append(bytes.Clone(raw[:at]), foreign...), '\n')); err == nil || !strings.Contains(err.Error(), "active leaf differs") {
		t.Fatalf("foreign attachment tail accepted: %v", err)
	}
}

func TestConversationExportThinkingValidation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		role  string
		block string
		want  string
	}{
		{"unsigned plaintext", "assistant", `{"type":"thinking","thinking":"fixture"}`, ""},
		{"empty plaintext", "assistant", `{"type":"thinking","thinking":"","signature":""}`, ""},
		{"missing plaintext", "assistant", `{"type":"thinking","signature":"private"}`, "invalid thinking block"},
		{"null plaintext", "assistant", `{"type":"thinking","thinking": null }`, "invalid thinking block"},
		{"invalid plaintext", "assistant", `{"type":"thinking","thinking":42}`, "invalid thinking block"},
		{"null signature", "assistant", `{"type":"thinking","thinking":"private","signature":null}`, "invalid thinking signature"},
		{"invalid signature", "assistant", `{"type":"thinking","thinking":"private","signature":{}}`, "invalid thinking signature"},
		{"unknown field", "assistant", `{"type":"thinking","thinking":"private","future":"private"}`, `unsupported thinking block field "future"`},
		{"wrong role", "user", `{"type":"thinking","thinking":"private"}`, "invalid thinking block"},
		{"redacted", "assistant", `{"type":"redacted_thinking","data":"private"}`, "unsupported semantic block"},
		{"nested result", "user", `{"type":"tool_result","tool_use_id":"t","content":[{"type":"thinking","thinking":"private"}]}`, `unsupported tool result block "thinking"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := transferBlocks(json.RawMessage("["+tc.block+"]"), tc.role)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("want safe refusal %q, got %v", tc.want, err)
			}
		})
	}
}

func TestConversationExportHistoryByteBoundary(t *testing.T) {
	history := transferFixture(t, transferMsg("u", "", "user", "question", ""), transferMsg("a", "u", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"))
	bookkeeping := []byte("{\"type\":\"last-prompt\",\"lastPrompt\":\"question\"}\n{\"type\":\"cost-state\",\"totalCostUSD\":1}\n{\"type\":\"mode\",\"mode\":\"normal\",\"sessionId\":\"native\"}\n")
	for _, crlf := range []bool{false, true} {
		t.Run(map[bool]string{false: "LF", true: "CRLF"}[crlf], func(t *testing.T) {
			prefix := bytes.Clone(history)
			if crlf {
				prefix = bytes.ReplaceAll(prefix, []byte("\n"), []byte("\r\n"))
			}
			before, err := exportFixture(prefix)
			if err != nil {
				t.Fatal(err)
			}
			after, err := exportFixture(append(bytes.Clone(prefix), bookkeeping...))
			if err != nil || before.HistoryBytes != len(prefix) || after.HistoryBytes != before.HistoryBytes || before.Digest == after.Digest {
				t.Fatalf("bookkeeping changed history boundary: before=%d after=%d err=%v", before.HistoryBytes, after.HistoryBytes, err)
			}
			for _, tail := range []map[string]any{
				transferMsg("new", "a", "assistant", []map[string]any{{"type": "text", "text": "new reply"}}, "end_turn"),
				{"type": "attachment", "uuid": "new", "parentUuid": "a", "attachment": map[string]any{"type": "model"}},
				{"type": "assistant", "isSidechain": true},
			} {
				raw := append(bytes.Clone(after.RawSource), transferFixture(t, tail)...)
				changed, err := exportFixture(raw)
				if err != nil || changed.HistoryBytes != len(raw) {
					t.Fatalf("non-bookkeeping append did not advance boundary: %v", err)
				}
			}
		})
	}
}

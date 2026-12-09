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

func TestConversationExportPreservesSessionOwnerAsBookkeeping(t *testing.T) {
	user := transferFixture(t, transferMsg("u", "", "user", "question", ""))
	assistant := transferFixture(t, transferMsg("a", "u", "assistant", []map[string]any{{"type": "text", "text": "reply"}}, "end_turn"))
	conversation := append(bytes.Clone(user), assistant...)
	want, err := exportFixture(conversation)
	if err != nil {
		t.Fatal(err)
	}
	// Native ownership rows have no message, timestamp, cwd or lineage UUID.
	owner := []byte(`{"type":"session-owner","accountUuid":"account-one","organizationUuid":"org-one","sessionId":"native"}` + "\n")
	updatedOwner := []byte(`{"type":"session-owner","accountUuid":"account-two","organizationUuid":"org-one","sessionId":"native"}` + "\n")
	for _, tc := range []struct {
		name  string
		parts [][]byte
	}{
		{"before", [][]byte{owner, conversation}},
		{"between", [][]byte{user, owner, assistant}},
		{"after", [][]byte{conversation, owner}},
		{"repeated", [][]byte{owner, user, owner, assistant, updatedOwner}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := bytes.Join(tc.parts, nil)
			out, err := exportFixture(raw)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(out.Messages, want.Messages) || out.Leaf != want.Leaf || !reflect.DeepEqual(out.Provenance, want.Provenance) {
				t.Fatal("ownership bookkeeping changed the exported conversation or active lineage")
			}
			sum := sha256.Sum256(raw)
			if !bytes.Equal(out.RawSource, raw) || out.Digest != hex.EncodeToString(sum[:]) || out.Digest == want.Digest {
				t.Fatal("ownership bookkeeping was not retained in raw provenance and its digest")
			}
		})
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

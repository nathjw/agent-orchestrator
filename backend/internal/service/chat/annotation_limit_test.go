package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestAnnotationCountAndExcerptSizeBoundaries(t *testing.T) {
	for _, side := range []bool{false, true} {
		t.Run(fmt.Sprintf("side=%v", side), func(t *testing.T) {
			validate := func(refs []ports.ChatExcerptReference) error {
				if !side {
					return validateExcerptReferences(refs, "c")
				}
				_, err := (&Service{}).validateSideReferences(context.Background(), "s", domain.SideConversation{ID: "side", MainConversationID: "c"}, refs)
				return err
			}
			refs := make([]ports.ChatExcerptReference, 0, 25)
			for i := range 25 {
				refs = append(refs, ports.ChatExcerptReference{ID: fmt.Sprint(i), ConversationID: "c", MessageID: "m", Text: "quote", Snapshot: &domain.ChatExcerptSnapshot{Version: 1, CaptureMode: "exact", RawText: "quote"}})
			}
			if err := validate(refs); err != nil {
				t.Fatalf("25 excerpts rejected: %v", err)
			}
			if err := validate(append(refs, refs[0])); !errors.Is(err, ErrExcerptInvalid) {
				t.Fatalf("26 excerpts: %v", err)
			}
			for _, field := range []string{"text", "raw", "comment", "turn"} {
				t.Run(field, func(t *testing.T) {
					invalid := append([]ports.ChatExcerptReference(nil), refs...)
					snapshot := *invalid[0].Snapshot
					invalid[0].Snapshot = &snapshot
					switch field {
					case "text":
						invalid[0].Text = strings.Repeat("x", 24*1024-24*len("quote")+1)
					case "raw":
						snapshot.RawText = strings.Repeat("x", 24*1024-24*len("quote")+1)
					case "comment":
						invalid[0].Comment = strings.Repeat("あ", 4097)
					case "turn":
						snapshot.SourceTurnID = "turn"
						snapshot.Turn = &domain.ChatExcerptTurnSnapshot{ID: "turn", Messages: []domain.ChatExcerptTurnMessage{{Role: "assistant", Text: strings.Repeat("x", 16*1024+13)}}}
					}
					if err := validate(invalid); !errors.Is(err, ErrExcerptInvalid) {
						t.Fatalf("25 annotations bypassed %s size limit: %v", field, err)
					}
				})
			}
		})
	}
}

func TestFileAnnotationCountBoundaries(t *testing.T) {
	ref := testFileReference()
	msg := ports.ChatUserMessage{}
	for range 25 {
		msg.Content = append(msg.Content, ports.ChatContent{Type: "file_reference", FileReference: &ref})
	}
	if err := validateFileReferenceContent(msg, "session"); err != nil {
		t.Fatalf("25 files rejected: %v", err)
	}
	captures, incomplete := replayFileReferences(string(mustFileContentJSON(t, msg.Content)))
	if incomplete || len(captures) != 25 {
		t.Fatalf("25-file replay: count=%d incomplete=%v", len(captures), incomplete)
	}
	msg.Content = append(msg.Content, msg.Content[0])
	if _, incomplete := replayFileReferences(string(mustFileContentJSON(t, msg.Content))); !incomplete {
		t.Fatal("26-file replay was not bounded")
	}
	if err := validateFileReferenceContent(msg, "session"); !errors.Is(err, ErrAnnotationLimit) {
		t.Fatalf("26 files: %v", err)
	}
}

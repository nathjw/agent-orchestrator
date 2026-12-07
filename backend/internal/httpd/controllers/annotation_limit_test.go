package controllers

import (
	"fmt"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestConversationAnnotationCountBoundary(t *testing.T) {
	for _, files := range []int{0, 12, 25} {
		t.Run(fmt.Sprintf("files=%d", files), func(t *testing.T) {
			line := 1
			req := SendConversationMessageRequest{Excerpts: make([]ConversationExcerptReferenceRequest, 25-files)}
			for i := range files {
				req.FileReferences = append(req.FileReferences, ConversationFileReferenceRequest(ports.ChatFileReference{ID: fmt.Sprint(i), SessionID: "s", Path: "a.go", Source: ports.ChatFileReferenceSource{Kind: "workspace"}, Side: "file", Line: 1, EndLine: 1, Lines: []ports.ChatFileReferenceLine{{Kind: "context", NewNo: &line, Text: "code"}}}))
			}
			if _, err := conversationContent(req); err != nil {
				t.Fatalf("25 annotations rejected: %v", err)
			}
			req.Excerpts = append(req.Excerpts, ConversationExcerptReferenceRequest{})
			if _, err := conversationContent(req); err == nil || err.code != "CHAT_ANNOTATION_LIMIT" {
				t.Fatalf("26 annotations: %v", err)
			}
		})
	}
}

package chat

import (
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func TestClientPayloadHashDistinguishesSender(t *testing.T) {
	msg := ports.ChatUserMessage{ClientMessageID: "c1", Text: "hi"}
	got, err := clientPayloadHash(msg)
	if err != nil {
		t.Fatalf("clientPayloadHash: %v", err)
	}

	withSender, err := clientPayloadHash(ports.ChatUserMessage{
		ClientMessageID: "c1", Text: "hi", SenderSessionID: "worker-1",
	})
	if err != nil {
		t.Fatalf("clientPayloadHash with sender: %v", err)
	}
	if withSender == got {
		t.Fatal("sender identity did not change the payload hash")
	}
}

func TestClientPayloadHashDistinguishesContinuation(t *testing.T) {
	ordinary := ports.ChatUserMessage{ClientMessageID: "c1", Text: "Continue from where you stopped."}
	continued := ordinary
	continued.Continuation = true
	first, err := clientPayloadHash(ordinary)
	if err != nil {
		t.Fatal(err)
	}
	second, err := clientPayloadHash(continued)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("continuation must change the client payload hash")
	}
}

func TestClientPayloadDistinguishesFileContents(t *testing.T) {
	ref := testFileReference()
	msg := ports.ChatUserMessage{ClientMessageID: "receipt", Text: "question", Content: []ports.ChatContent{{Type: "file_reference", FileReference: &ref}}}
	original, err := clientPayloadHash(msg)
	if err != nil {
		t.Fatal(err)
	}
	ref.Lines[0].Text = "different code"
	changed, err := clientPayloadHash(msg)
	if err != nil {
		t.Fatal(err)
	}
	if changed == original {
		t.Fatal("changed captured code reused a receipt")
	}
}

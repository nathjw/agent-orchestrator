package workqueue

import (
	"encoding/base64"
	"io"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestQueueAttachmentsPersistEditReplayAndScope(t *testing.T) {
	s, st, _ := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	content := []byte("Read this specification")
	files := []AttachmentInput{{Name: "brief.txt", MimeType: "text/plain", Data: base64.StdEncoding.EncodeToString(content), Content: content, Ext: ".txt"}}
	in := ItemInput{Title: "Test work", ClientRequestID: "files", LaneID: view(t, s).Lanes[0].ID, Prompt: "Implement the attached brief", Attachments: &files}
	item, err := s.Create(t.Context(), "p", in)
	if err != nil || len(item.Attachments) != 1 {
		t.Fatal(item, err)
	}
	saved, found, err := st.GetWorkQueueItem(t.Context(), item.ID)
	if err != nil || !found || saved.Attachments[0].Name != "brief.txt" {
		t.Fatal(saved, err)
	}
	// A new service/store handle reads the canonical bytes after navigation/restart.
	file, _, err := attachmentstore.New(root).ForWorkQueue().Open(t.Context(), domain.SessionID(item.ID), saved.Attachments[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	_ = file.Close()
	if err != nil || string(data) != string(content) {
		t.Fatal(string(data), err)
	}
	again, err := s.Create(t.Context(), "p", in)
	if err != nil || again.ID != item.ID || again.Attachments[0] != saved.Attachments[0] {
		t.Fatal(again, err)
	}
	edited, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: "Changed prompt", Revision: item.Revision})
	if err != nil || len(edited.Attachments) != 1 {
		t.Fatal(edited, err)
	}
	retained := []AttachmentInput{{Path: edited.Attachments[0].Path, Name: "forged name"}}
	edited, err = s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: edited.Prompt, Revision: edited.Revision, Attachments: &retained})
	if err != nil || edited.Attachments[0].Name != "brief.txt" {
		t.Fatal(edited, err)
	}
	other := add(t, s, "other", item.LaneID)
	if _, err = s.Edit(t.Context(), "p", other.ID, ItemInput{LaneID: other.LaneID, Prompt: other.Prompt, Revision: other.Revision, Attachments: &retained}); err == nil {
		t.Fatal("accepted foreign attachment")
	}
	empty := []AttachmentInput{}
	removed, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: edited.Revision, Attachments: &empty})
	if err != nil || len(removed.Attachments) != 0 {
		t.Fatal(removed, err)
	}
	_, err = s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: edited.Revision, Attachments: &files})
	if err == nil {
		t.Fatal("accepted stale edit")
	}
}

func TestQueueAttachmentValidationDoesNotSavePartialLists(t *testing.T) {
	s, _, _ := fixture(t)
	s.d.Attachments = attachmentstore.New(t.TempDir())
	for _, files := range [][]AttachmentInput{
		{{Name: "invalid.txt", Data: "not decoded"}},
		{{Path: "../../other"}},
		make([]AttachmentInput, 9),
		{{Content: []byte("same"), Ext: ".txt", Name: "same.txt"}, {Content: []byte("same"), Ext: ".txt", Name: "same.txt"}},
	} {
		if _, err := s.saveAttachments(t.Context(), "wq-test", nil, &files); err == nil {
			t.Fatal("accepted invalid files", files)
		}
	}
}

func TestQueueAttachmentCombinedBudgetAndFilenameIdentity(t *testing.T) {
	s, _, _ := fixture(t)
	s.d.Attachments = attachmentstore.New(t.TempDir())
	saved := []domain.WorkQueueAttachment{{Path: "attachment-first.txt", Bytes: 50 << 20}, {Path: "attachment-second.txt", Bytes: 50 << 20}}
	files := []AttachmentInput{{Path: saved[0].Path}, {Path: saved[1].Path}, {Name: "extra.txt", Content: []byte("x"), Ext: ".txt"}}
	if _, err := s.saveAttachments(t.Context(), "wq-budget", saved, &files); err == nil {
		t.Fatal("accepted retained plus new files above the total budget")
	}
	files = []AttachmentInput{{Name: "one.txt", Content: []byte("same bytes"), Ext: ".txt"}, {Name: "two.txt", Content: []byte("same bytes"), Ext: ".txt"}}
	descriptors, err := s.saveAttachments(t.Context(), "wq-names", nil, &files)
	if err != nil || len(descriptors) != 2 || descriptors[0].Path == descriptors[1].Path {
		t.Fatal("files with different names lost their identity", descriptors, err)
	}
}

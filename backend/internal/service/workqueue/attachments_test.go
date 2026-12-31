package workqueue

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

func TestQueuePromptFilesSurviveInputReceipt(t *testing.T) {
	ctx := t.Context()
	s, st, _, _, driver, item, root := ownedInputFixtureAt(t, t.TempDir(), settingsFixture(),
		AttachmentInput{Name: "brief.md", MimeType: "text/markdown", Content: []byte("# Brief"), Ext: ".md"})
	sweep(t, s, 1)
	owner, found, err := st.GetSession(ctx, root.TargetSessionID)
	require.NoError(t, err)
	require.True(t, found)
	turn := driver.turns[owner.ClientRequestID]
	require.NoError(t, st.RecordConversationInputReceipt(ctx, turn.provider, turn.provider, time.Now().UTC()))
	page, err := st.LoadConversationSnapshotPage(ctx, turn.conversation, 0, 1)
	require.NoError(t, err)
	require.Len(t, page.Messages, 1)
	msg := page.Messages[0]
	require.NotNil(t, msg.Presentation)
	require.Equal(t, "processed", msg.Presentation.Delivery.State)
	files, prompt, _ := s.PromptFiles(ctx, owner, msg)
	require.Equal(t, msg.Text, prompt)
	require.Len(t, files, 1)
	require.Equal(t, item.Attachments[0], files[0].Saved)
}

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

func TestQueueAttachmentSnapshot(t *testing.T) {
	ctx := t.Context()
	s, st, _ := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	lane := view(t, s).Lanes[0].ID
	create := func(t *testing.T, id string, content []byte) domain.WorkQueueItem {
		t.Helper()
		files := []AttachmentInput{{Content: content, MimeType: "text/plain", Ext: ".txt"}}
		item, err := s.Create(ctx, "p", ItemInput{ClientRequestID: id, Title: "Check", LaneID: lane, Prompt: "Review", Attachments: &files})
		require.NoError(t, err)
		return item
	}
	read := func(ctx context.Context, row domain.WorkQueueItem) (AttachmentSnapshot, error) {
		return s.ReadAttachment(ctx, "p", row.ID, AttachmentReview{CreatedAt: row.CreatedAt, Revision: row.Revision, AttachmentID: row.Attachments[0].Path})
	}
	refused := func(t *testing.T, row domain.WorkQueueItem, code string) {
		t.Helper()
		out, err := read(ctx, row)
		var typed *apierr.Error
		require.ErrorAs(t, err, &typed)
		require.Equal(t, code, typed.Code)
		require.Zero(t, len(out.Content))
		require.Empty(t, out.Fingerprint)
	}

	content := []byte("saved")
	item := create(t, "first", content)
	twin := create(t, "second", content)
	require.Equal(t, item.Attachments, twin.Attachments)
	owner, key := domain.SessionID(item.ID), item.Attachments[0].Path
	require.Equal(t, key, item.Attachments[0].Name) // Unnamed upload.
	out, err := read(ctx, item)
	require.NoError(t, err)
	require.Equal(t, content, out.Content)
	require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(content)), out.Fingerprint)
	metadata := item.Attachments[0]
	metadata.MimeType = "image/png"
	_, verified := metadata.VerifiedFingerprint(content)
	require.False(t, verified)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	out, err = read(cancelled, item)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, len(out.Content))

	// Neither a matching session nor another queue owner can fill a pruned file.
	require.NoError(t, s.d.Attachments.PutCanonical(ctx, owner, key, content))
	queue := s.d.Attachments.ForWorkQueue()
	require.NoError(t, queue.RemoveSession(ctx, owner))
	refused(t, item, "WORK_QUEUE_ATTACHMENT_NOT_FOUND")
	_, err = read(ctx, twin)
	require.NoError(t, err)
	for _, replacement := range []string{"longer!", "other"} {
		require.NoError(t, queue.PutCanonical(ctx, owner, key, []byte(replacement)))
		refused(t, item, "WORK_QUEUE_ATTACHMENT_CHANGED")
		require.NoError(t, queue.RemoveSession(ctx, owner))
	}

	limit := create(t, "limit", make([]byte, 16<<20))
	out, err = read(ctx, limit)
	require.NoError(t, err)
	require.Len(t, out.Content, 16<<20)
	large := make([]byte, (16<<20)+1)
	row := create(t, "over", large)
	refused(t, row, "WORK_QUEUE_ATTACHMENT_TOO_LARGE")
	out, err = s.ReadAttachment(ctx, "p", row.ID, AttachmentReview{
		CreatedAt: row.CreatedAt, Revision: row.Revision, AttachmentID: row.Attachments[0].Path, Original: true,
	})
	require.NoError(t, err)
	defer out.Stream.Close()
	digest := sha256.New()
	require.NoError(t, out.Stream.Write(ctx, digest))
	require.Equal(t, sha256.Sum256(large), [sha256.Size]byte(digest.Sum(nil)))

	t.Run("large saved Markdown", func(t *testing.T) {
		// Split a scalar at both a verification block and the old size limit.
		text := append(bytes.Repeat([]byte("a"), (16<<20)-1), "🌉 End"...)
		files := []AttachmentInput{{Name: "survey.md", Content: text, MimeType: "text/markdown", Ext: ".md"}}
		row, err := s.Create(ctx, "p", ItemInput{ClientRequestID: "markdown", Title: "Notes", LaneID: lane, Prompt: "Review", Attachments: &files})
		require.NoError(t, err)
		got, err := read(ctx, row)
		require.NoError(t, err)
		require.NotNil(t, got.Stream)
		require.Empty(t, got.Content)
		require.Equal(t, fmt.Sprintf("%x", sha256.Sum256(text)), got.Fingerprint)
		var sent bytes.Buffer
		err = got.Stream.Write(ctx, &sent)
		got.Stream.Close()
		require.NoError(t, err)
		require.True(t, bytes.Equal(text, sent.Bytes()))

		s.d.Store = attachmentMutationStore{Store: st, afterRead: func(ctx context.Context, item domain.WorkQueueItem) {
			s.d.Store = st
			_, err := s.Edit(ctx, "p", item.ID, ItemInput{Revision: item.Revision, LaneID: lane, Prompt: "Revised"})
			require.NoError(t, err)
		}}
		refused(t, row, "WORK_QUEUE_CHANGED")
		row, err = s.Item(ctx, "p", row.ID)
		require.NoError(t, err)
		owner := domain.SessionID(row.ID)
		require.NoError(t, queue.RemoveSession(ctx, owner))
		text[len(text)-1] = '!'
		require.NoError(t, queue.PutCanonical(ctx, owner, row.Attachments[0].Path, text))
		refused(t, row, "WORK_QUEUE_ATTACHMENT_CHANGED")
	})

	for _, test := range []struct {
		name, ext, mime, prefix, tail string
		valid                         bool
	}{
		{"commented-markdown", ".md", "text/markdown", "<!-- generated -->\n# Survey\n", "End", true},
		{"csv-header", ".csv", "text/csv", "BMI,Age\n", "23,32", true},
		{"html-after-comment", ".md", "text/markdown", "<!-- generated -->\n<!doctype html><html>", "</html>", false},
		{"csv-nul", ".csv", "text/csv", "BMI,Age\n", "\x00", false},
		{"invalid-utf8", ".md", "text/markdown", "<!-- generated -->\n# Survey\n", "\xff", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := bytes.Repeat([]byte("a"), 17<<20)
			copy(data, test.prefix)
			copy(data[len(data)-len(test.tail):], test.tail)
			files := []AttachmentInput{{Name: "survey" + test.ext, Content: data, MimeType: test.mime, Ext: test.ext}}
			row, err := s.Create(ctx, "p", ItemInput{ClientRequestID: test.name, Title: "Survey", LaneID: lane, Prompt: "Review", Attachments: &files})
			require.NoError(t, err)
			if !test.valid {
				refused(t, row, "WORK_QUEUE_ATTACHMENT_TOO_LARGE")
				return
			}
			got, err := read(ctx, row)
			require.NoError(t, err)
			require.NotNil(t, got.Stream)
			defer got.Stream.Close()
			hash := sha256.New()
			require.NoError(t, got.Stream.Write(ctx, hash))
			require.Equal(t, sha256.Sum256(data), [sha256.Size]byte(hash.Sum(nil)))
		})
	}

	t.Run("read failure after partial data", func(t *testing.T) {
		cause := errors.New("disk read failed")
		r := io.MultiReader(strings.NewReader("part"), iotest.ErrReader(cause))
		data, err := readAttachmentBytes(ctx, r, 8)
		require.ErrorIs(t, err, cause)
		require.Nil(t, data)
	})

	t.Run("unreadable queue store", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "work-queue"), nil, 0600))
		original := s.d.Attachments
		defer func() { s.d.Attachments = original }()
		s.d.Attachments = attachmentstore.New(root)
		out, err := read(ctx, twin)
		require.Error(t, err)
		require.NotErrorIs(t, err, fs.ErrNotExist)
		var typed *apierr.Error
		require.False(t, errors.As(err, &typed), "unexpected API error: %v", err)
		require.Zero(t, len(out.Content))
		require.Empty(t, out.Fingerprint)
	})

	// Desktop can commit an edit between the ownership lookup and file open.
	for _, mode := range []string{"retain", "replace", "remove-last"} {
		t.Run(mode, func(t *testing.T) {
			row := create(t, mode, content)
			s.d.Store = attachmentMutationStore{Store: st, afterRead: func(ctx context.Context, item domain.WorkQueueItem) {
				s.d.Store = st
				edit := ItemInput{Revision: item.Revision, LaneID: lane, Prompt: "Revised"}
				switch mode {
				case "replace":
					files := attachmentBytes("plan.txt", "other")
					edit.Attachments = &files
				case "remove-last":
					edit.Attachments = &[]AttachmentInput{}
				}
				_, err := s.Edit(ctx, "p", item.ID, edit)
				require.NoError(t, err)
				if mode == "remove-last" {
					// Force a generic directory-open error after pruning without
					// relying on the timing of the store's final directory check.
					ownerDir := filepath.Join(root, "work-queue", "attachments", item.ID)
					require.NoError(t, os.WriteFile(ownerDir, nil, 0600))
				}
			}}
			refused(t, row, "WORK_QUEUE_CHANGED")
		})
	}
}

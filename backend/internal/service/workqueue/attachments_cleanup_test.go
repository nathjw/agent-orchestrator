package workqueue

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

type attachmentMutationStore struct {
	Store
	createErr  error
	beforeEdit func(context.Context) error
	afterRead  func(context.Context, domain.WorkQueueItem)
	readErr    func(domain.WorkQueueItem) error
}

func (s attachmentMutationStore) CreateWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) (domain.WorkQueueItem, error) {
	if s.createErr != nil {
		return domain.WorkQueueItem{}, s.createErr
	}
	return s.Store.CreateWorkQueueItem(ctx, item)
}
func (s attachmentMutationStore) EditWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) error {
	if s.beforeEdit != nil {
		if err := s.beforeEdit(ctx); err != nil {
			return err
		}
	}
	return s.Store.EditWorkQueueItem(ctx, item)
}
func (s attachmentMutationStore) GetWorkQueueItem(ctx context.Context, id string) (domain.WorkQueueItem, bool, error) {
	item, found, err := s.Store.GetWorkQueueItem(ctx, id)
	if found && err == nil && s.readErr != nil {
		if readErr := s.readErr(item); readErr != nil {
			return item, false, readErr
		}
	}
	if found && err == nil && s.afterRead != nil {
		s.afterRead(ctx, item)
	}
	return item, found, err
}

func attachmentBytes(name, content string) []AttachmentInput {
	return []AttachmentInput{{Name: name, MimeType: "text/plain", Data: base64.StdEncoding.EncodeToString([]byte(content)), Content: []byte(content), Ext: ".txt"}}
}

func assertQueueFiles(t *testing.T, root, id string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "work-queue", "attachments", id))
	if len(names) == 0 && errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != len(names) {
		t.Fatalf("canonical files = %v, want %v", entries, names)
	}
	for _, name := range names {
		file, _, err := attachmentstore.New(root).ForWorkQueue().Open(t.Context(), domain.SessionID(id), name)
		if err != nil {
			t.Fatalf("retained file %s unavailable: %v", name, err)
		}
		_ = file.Close()
	}
}

func TestQueueAttachmentCleanupAfterReplacementRemovalAndDeletion(t *testing.T) {
	s, _, _ := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	files := attachmentBytes("old.txt", "old")
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "cleanup", LaneID: view(t, s).Lanes[0].ID, Prompt: "Use files", Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	oldPath := item.Attachments[0].Path
	files = attachmentBytes("new.txt", "new")
	item, err = s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	assertQueueFiles(t, root, item.ID, item.Attachments[0].Path)
	if _, _, err := s.d.Attachments.ForWorkQueue().Open(t.Context(), domain.SessionID(item.ID), oldPath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("replaced bytes remain", err)
	}
	empty := []AttachmentInput{}
	item, err = s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &empty})
	if err != nil {
		t.Fatal(err)
	}
	assertQueueFiles(t, root, item.ID)
	item, err = s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(t.Context(), "p", item.ID, item.Revision-1); err == nil {
		t.Fatal("accepted stale delete")
	}
	assertQueueFiles(t, root, item.ID, item.Attachments[0].Path)
	if err := s.Delete(t.Context(), "p", item.ID, item.Revision); err != nil {
		t.Fatal(err)
	}
	assertQueueFiles(t, root, item.ID)
}

func TestQueueAttachmentCleanupAfterFailedMutations(t *testing.T) {
	for _, failure := range []string{"create", "partial write", "edit", "cancelled edit"} {
		t.Run(failure, func(t *testing.T) {
			s, st, _ := fixture(t)
			root := t.TempDir()
			s.d.Attachments = attachmentstore.New(root)
			files := attachmentBytes("first.txt", "first")
			input := ItemInput{Title: "Test work", ClientRequestID: "failed", LaneID: view(t, s).Lanes[0].ID, Prompt: "Use files", Attachments: &files}
			if failure == "create" {
				s.d.Store = attachmentMutationStore{Store: st, createErr: errors.New("database write failed")}
			}
			if failure == "partial write" {
				files = append(files, AttachmentInput{Name: "bad.svg", Content: []byte("bad"), Ext: ".svg"})
			}
			item, err := s.Create(t.Context(), "p", input)
			if failure == "create" || failure == "partial write" {
				if err == nil {
					t.Fatal("expected failed create")
				}
				assertQueueFiles(t, root, "wq-failed")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.d.Store = attachmentMutationStore{Store: st, beforeEdit: func(context.Context) error {
				if failure == "cancelled edit" {
					cancel()
					return context.Canceled
				}
				return errors.New("database write failed")
			}}
			files = attachmentBytes("second.txt", "second")
			_, err = s.Edit(ctx, "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &files})
			if err == nil {
				t.Fatal("expected failed edit")
			}
			assertQueueFiles(t, root, item.ID, item.Attachments[0].Path)
		})
	}
}

func TestQueueAttachmentCleanupKeepsFilesAfterClaimWins(t *testing.T) {
	s, st, _ := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	files := attachmentBytes("claimed.txt", "claimed")
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "claimed", LaneID: view(t, s).Lanes[0].ID, Prompt: "Use files", Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	queue := view(t, s).Queue
	if _, err := s.SetRunning(t.Context(), "p", queue.Revision, true); err != nil {
		t.Fatal(err)
	}
	s.d.Store = attachmentMutationStore{Store: st, beforeEdit: func(ctx context.Context) error {
		claimed, found, err := st.ClaimWorkQueueItem(ctx, "p", "attempt", "dispatch", time.Now())
		if err != nil || !found || claimed.ID != item.ID {
			t.Fatalf("claim = %v %v %v", claimed, found, err)
		}
		return nil
	}}
	files = attachmentBytes("discarded.txt", "discarded")
	if _, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &files}); err == nil {
		t.Fatal("edit beat a committed claim")
	}
	assertQueueFiles(t, root, item.ID, item.Attachments[0].Path)
	if err := s.Delete(t.Context(), "p", item.ID, item.Revision); err == nil {
		t.Fatal("deleted claimed item")
	}
	assertQueueFiles(t, root, item.ID, item.Attachments[0].Path)
}

func TestQueueAttachmentCleanupSerializesConcurrentReattachment(t *testing.T) {
	s, st, _ := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	files := attachmentBytes("old.txt", "old")
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "concurrent", LaneID: view(t, s).Lanes[0].ID, Prompt: "Use files", Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	type cleanupGate struct{}
	entered, release := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	reads := 0
	s.d.Store = attachmentMutationStore{Store: st, afterRead: func(ctx context.Context, row domain.WorkQueueItem) {
		if ctx.Value(cleanupGate{}) != true || row.Revision != item.Revision+1 {
			return
		}
		reads++
		if reads == 2 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}}
	newFiles := attachmentBytes("new.txt", "new")
	first := make(chan error, 1)
	go func() {
		_, err := s.Edit(context.WithValue(t.Context(), cleanupGate{}, true), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &newFiles})
		first <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("cleanup did not reach the committed snapshot")
	}
	second := make(chan error, 1)
	go func() {
		_, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision + 1, Attachments: &files})
		second <- err
	}()
	select {
	case err := <-second:
		close(release)
		t.Fatalf("second edit crossed the ownership cleanup fence: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	for _, done := range []chan error{first, second} {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("edit did not finish")
		}
	}
	final, err := s.Item(t.Context(), "p", item.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertQueueFiles(t, root, item.ID, final.Attachments[0].Path)
}

func TestQueueAttachmentCleanupRetriesWithoutRiskingUnverifiedReferences(t *testing.T) {
	s, st, _ := fixture(t)
	root := t.TempDir()
	s.d.Attachments = attachmentstore.New(root)
	files := attachmentBytes("old.txt", "old")
	item, err := s.Create(t.Context(), "p", ItemInput{Title: "Test work", ClientRequestID: "retry-cleanup", LaneID: view(t, s).Lanes[0].ID, Prompt: "Use files", Attachments: &files})
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	s.d.Store = attachmentMutationStore{Store: st, readErr: func(row domain.WorkQueueItem) error {
		if row.Revision == item.Revision+1 {
			reads++
			if reads == 2 {
				return errors.New("ownership read unavailable")
			}
		}
		return nil
	}}
	files = attachmentBytes("new.txt", "new")
	if _, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision, Attachments: &files}); err == nil {
		t.Fatal("cleanup failure was hidden")
	}
	saved, found, err := st.GetWorkQueueItem(t.Context(), item.ID)
	if err != nil || !found {
		t.Fatal(saved, err)
	}
	assertQueueFiles(t, root, item.ID, item.Attachments[0].Path, saved.Attachments[0].Path)
	// A stale retry still repairs garbage after rereading durable ownership.
	if _, err := s.Edit(t.Context(), "p", item.ID, ItemInput{LaneID: item.LaneID, Prompt: item.Prompt, Revision: item.Revision}); err == nil {
		t.Fatal("stale edit accepted")
	}
	assertQueueFiles(t, root, item.ID, saved.Attachments[0].Path)
}

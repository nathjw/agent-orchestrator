package attachmentstore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestQueuePruneRetainsReferencesAndIsolatesSessionHistory(t *testing.T) {
	store := New(t.TempDir())
	queue := store.ForWorkQueue()
	for _, target := range []*Store{store, queue} {
		for _, name := range []string{"attachment-keep.txt", "attachment-remove.txt"} {
			if err := target.PutCanonical(t.Context(), "wq-item", name, []byte(name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := queue.PruneCanonical(t.Context(), "wq-item", []string{"attachment-keep.txt"}); err != nil {
		t.Fatal(err)
	}
	file, _, err := queue.Open(t.Context(), "wq-item", "attachment-keep.txt")
	if err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	if _, _, err := queue.Open(t.Context(), "wq-item", "attachment-remove.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("removed queue bytes remain", err)
	}
	if err := queue.PruneCanonical(t.Context(), "wq-item", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := queue.Open(t.Context(), "wq-item", "attachment-keep.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("deleted queue owner still has bytes", err)
	}
	for _, name := range []string{"attachment-keep.txt", "attachment-remove.txt"} {
		file, _, err := store.Open(t.Context(), "wq-item", name)
		if err != nil {
			t.Fatal("queue cleanup affected ordinary session history", err)
		}
		_ = file.Close()
	}
}

func TestQueueNamespaceRejectsSymlinksForWritesReadsAndCleanup(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "work-queue")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	queue := New(root).ForWorkQueue()
	if err := queue.PutCanonical(t.Context(), "wq-item", "attachment-test.txt", []byte("test")); err == nil {
		t.Fatal("followed queue namespace symlink on write")
	}
	if _, _, err := queue.Open(t.Context(), "wq-item", "attachment-test.txt"); err == nil {
		t.Fatal("followed queue namespace symlink on read")
	}
	if err := queue.PruneCanonical(t.Context(), "wq-item", nil); err == nil {
		t.Fatal("followed queue namespace symlink during cleanup")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("external directory was changed", entries, err)
	}
}

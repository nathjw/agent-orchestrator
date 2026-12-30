package attachmentstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPreviewStream(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	store := New(dir)
	data := make([]byte, MaxFileBytes-1)
	copy(data, "%PDF-1.7")
	name := "attachment-012345.pdf"
	saved := Uploaded(WorkspaceDir+"/"+name, "Survey.pdf", "application/pdf", ".pdf", data).Saved
	require.NoError(t, store.PutCanonical(ctx, "lead", name, data))
	wrong := saved
	wrong.Name = "other.pdf"
	_, err := store.OpenPreview(ctx, "lead", name, wrong)
	require.ErrorIs(t, err, fs.ErrInvalid)
	p, err := store.OpenPreview(ctx, "lead", name, saved)
	require.NoError(t, err)
	defer p.Close()
	require.Equal(t, "application/pdf", p.Type)
	require.NoError(t, p.Write(ctx, io.Discard))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, p.Write(cancelled, io.Discard), context.Canceled)

	// A same-length in-place change cannot substitute bytes after verification.
	f, err := os.OpenFile(filepath.Join(dir, durableDir, "lead", name), os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt([]byte("changed"), blockSize)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	var sent bytes.Buffer
	require.ErrorIs(t, p.Write(ctx, &sent), fs.ErrInvalid)
	require.Equal(t, data[:blockSize], sent.Bytes())
}

func TestPreviewTextAcrossBlocks(t *testing.T) {
	ctx := t.Context()
	store := New(t.TempDir())
	for i, test := range []struct {
		tail  string
		valid bool
	}{
		{"🌉", true}, {"a🌉", true}, {"ab🌉", true}, {"abc🌉", true},
		{"abc\x00", false}, {"abcd\xff", false}, {"ab\xf0\x9f\x8c", false},
	} {
		data := append(bytes.Repeat([]byte("a"), blockSize-3), test.tail...)
		name := fmt.Sprintf("attachment-%d.md", i)
		saved := Uploaded(WorkspaceDir+"/"+name, "Survey.md", "text/markdown", ".md", data).Saved
		require.NoError(t, store.PutCanonical(ctx, "lead", name, data))
		p, err := store.OpenPreview(ctx, "lead", name, saved)
		require.NoError(t, err)
		p.Close()
		require.Equal(t, test.valid, p.UTF8Text, "tail %q", test.tail)
	}
}

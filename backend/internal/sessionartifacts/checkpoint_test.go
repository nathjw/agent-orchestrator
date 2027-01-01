package sessionartifacts

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestCheckpointPaths(t *testing.T) {
	for _, name := range []string{"", "..", "../state.txt", "a/../state.txt", "/root.txt", `D:\state.txt`, `a\state.txt`, ".versions", "CON.txt", "prn.json", "COM1.txt", "result.exe", "bad:ads.txt", "x\x00.json", "x\n.md", "-a.md", "$x.txt", "A B.txt"} {
		require.False(t, ValidCheckpointName(name), name)
	}
	const name = "cursor-2.json"
	require.True(t, ValidCheckpointName(name))
	dir := t.TempDir()
	file := filepath.Join(dir, name)
	require.NoError(t, os.Mkdir(file, 0700))
	_, err := ReadCheckpointOutput(dir, name)
	require.Error(t, err)
	other := t.TempDir()
	source := filepath.Join(other, "original")
	require.NoError(t, os.WriteFile(source, []byte("data"), 0600))
	if os.Link(source, filepath.Join(other, name)) == nil {
		_, err = ReadCheckpointOutput(other, name)
		require.Error(t, err)
	}
	if os.Symlink(source, filepath.Join(dir, "link.md")) == nil {
		_, err = ReadCheckpointOutput(dir, "link.md")
		require.Error(t, err)
		redirected := filepath.Join(dir, "alias")
		require.NoError(t, os.Symlink(other, redirected))
		_, err = CheckpointOutput(redirected, name)
		require.ErrorIs(t, err, ErrNotRegistrable)
	}
	ref := domain.CheckpointRef{Name: name, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("data"))), Size: 4}
	require.Error(t, WriteCheckpointInput(dir, ref, []byte("fake")))
	require.NoError(t, os.Mkdir(filepath.Join(dir, CheckpointInputDir), 0700))
	require.Error(t, WriteCheckpointInput(dir, ref, []byte("data")))
}

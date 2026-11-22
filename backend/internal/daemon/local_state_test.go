//go:build ao_local && !windows

package daemon

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLocalProfileSecuresOnlyItsOwnStateDirectory(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "ao-data")
	if err := os.Mkdir(root, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o775); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(parent)
	if err := prepareLocalStateDirectory(root); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(parent)
	info, _ := os.Stat(root)
	if info.Mode().Perm() != 0o700 || before.Mode().Perm() != after.Mode().Perm() {
		t.Fatal("state root was not protected independently of its parent")
	}
	link := filepath.Join(parent, "linked-data")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	if err := prepareLocalStateDirectory(link); err == nil {
		t.Fatal("symlink state root accepted")
	}
	if err := prepareLocalStateDirectory(string(filepath.Separator)); err == nil {
		t.Fatal("filesystem root accepted as AO state")
	}
	if err := prepareLocalStateDirectory("relative"); err == nil {
		t.Fatal("relative state path accepted")
	}
}

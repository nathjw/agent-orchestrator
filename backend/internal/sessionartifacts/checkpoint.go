package sessionartifacts

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

var checkpointName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,89}\.(json|txt|md|csv|yaml|yml|jsonl)$`)
var reservedDevice = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9]|lpt[0-9])\.`)

func ValidCheckpointName(name string) bool {
	return checkpointName.MatchString(name) && !reservedDevice.MatchString(name) && !strings.Contains(name, "..") && !Skips(name)
}

// Never open an output through a redirected session directory. The selected
// basename has no path components, including on Windows.
func CheckpointOutput(dir, name string) (os.FileInfo, error) {
	if !ValidCheckpointName(name) || !filepath.IsAbs(dir) {
		return nil, ErrNotRegistrable
	}
	for _, p := range []string{filepath.Dir(dir), dir} {
		info, err := os.Lstat(p)
		if err != nil || !info.IsDir() {
			return nil, ErrNotRegistrable
		}
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > domain.MaxCheckpointBytes {
		return nil, ErrNotRegistrable
	}
	return info, nil
}

const CheckpointInputDir = ".ao-checkpoint"

// Materialize a disposable read-only copy, never a link to a retained blob.
// Refuse collisions with paths already present in a project checkout.
func WriteCheckpointInput(workspace string, ref domain.CheckpointRef, data []byte) error {
	if !ValidCheckpointName(ref.Name) || !ref.Matches(data) {
		return ErrNotRegistrable
	}
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	if err = root.Mkdir(CheckpointInputDir, 0700); err != nil {
		return err
	}
	f, err := root.OpenFile(filepath.Join(CheckpointInputDir, ref.Name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0400)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

func ReadCheckpointOutput(dir, name string) ([]byte, error) {
	before, err := CheckpointOutput(dir, name)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(before, info) || !ownedCheckpoint(f, info) {
		return nil, ErrNotRegistrable
	}
	data, err := io.ReadAll(io.LimitReader(f, domain.MaxCheckpointBytes+1))
	if err != nil {
		return nil, err
	}
	after, err := CheckpointOutput(dir, name)
	if err != nil || !os.SameFile(before, after) || before.Size() != int64(len(data)) || after.Size() != before.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, domain.ErrArtifactUnsettled
	}
	return data, nil
}

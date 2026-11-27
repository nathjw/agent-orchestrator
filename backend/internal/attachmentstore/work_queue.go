package attachmentstore

import (
	"context"
	"errors"
	"io"
	"io/fs"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ForWorkQueue isolates pending-item owners from ordinary session IDs/history.
func (s *Store) ForWorkQueue() *Store {
	if s == nil || s.dataDir == "" {
		return New("")
	}
	store := New(s.dataDir)
	store.workQueue = true
	return store
}

// PruneCanonical removes files outside the owner's committed reference list.
// The caller must serialize reference-list mutations and writes for this owner.
func (s *Store) PruneCanonical(ctx context.Context, id domain.SessionID, keep []string) error {
	if len(keep) == 0 {
		return s.RemoveSession(ctx, id)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateSessionID(id); err != nil {
		return err
	}
	retained := make(map[string]bool, len(keep))
	for _, name := range keep {
		if err := validateName(name); err != nil {
			return err
		}
		retained[name] = true
	}
	root, err := s.openCanonicalSession(ctx, id, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	for {
		entries, readErr := dir.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if retained[entry.Name()] {
				continue
			}
			// Remove unlinks symlinks rather than following them. All operations
			// remain relative to the validated, symlink-fenced owner root.
			if err := root.Remove(entry.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}

package store

import (
	"context"
	"fmt"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

// ListArchivedProjects returns the durable archived project records.
func (s *Store) ListArchivedProjects(ctx context.Context) ([]domain.ProjectRecord, error) {
	rows, err := s.qr.ListArchivedProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list archived projects: %w", err)
	}
	out := make([]domain.ProjectRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, projectRowFromGen(row))
	}
	return out, nil
}

// RestoreProject clears the archive marker and reports whether a project changed.
func (s *Store) RestoreProject(ctx context.Context, id string) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.RestoreProject(ctx, domain.ProjectID(id))
	if err != nil {
		return false, fmt.Errorf("restore project %s: %w", id, err)
	}
	return n > 0, nil
}

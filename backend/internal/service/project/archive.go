package project

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// ListArchived preserves registration metadata even when original folders are gone.
func (m *Service) ListArchived(ctx context.Context) ([]Summary, error) {
	rows, err := m.store.ListArchivedProjects(ctx)
	if err != nil {
		return nil, apierr.Internal("PROJECTS_LIST_FAILED", "Failed to load archived projects")
	}
	out := make([]Summary, 0, len(rows))
	for _, row := range rows {
		exists, statErr := folderExists(row.Path)
		at := row.ArchivedAt
		out = append(out, Summary{ID: domain.ProjectID(row.ID), Name: projectDisplayName(row), Path: row.Path, Kind: row.Kind.WithDefault(), FolderMissing: statErr == nil && !exists, ArchivedAt: &at})
	}
	return out, nil
}

// Restore only restores registration. It preserves config, repository associations,
// and session history; resuming an archived agent is a separate session operation.
func (m *Service) Restore(ctx context.Context, id domain.ProjectID) (Project, error) {
	if err := validateProjectID(id); err != nil {
		return Project{}, err
	}
	row, ok, err := m.store.GetProject(ctx, string(id))
	if err != nil {
		return Project{}, apierr.Internal("PROJECT_RESTORE_FAILED", "Failed to load archived project")
	}
	if !ok {
		return Project{}, apierr.NotFound("PROJECT_NOT_FOUND", "Unknown project")
	}
	if row.ArchivedAt.IsZero() {
		return m.projectFromRow(ctx, row), nil
	}
	ok, err = m.store.RestoreProject(ctx, string(id))
	if err != nil {
		return Project{}, apierr.Internal("PROJECT_RESTORE_FAILED", "Failed to restore project")
	}
	if !ok {
		return Project{}, apierr.Conflict("PROJECT_RESTORE_CONFLICT", "Another active project uses this path, or the registration changed. Refresh the archive before retrying.", nil)
	}
	return m.projectFromRow(ctx, row), nil
}

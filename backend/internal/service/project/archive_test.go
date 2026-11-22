package project_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/project"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestArchivedProjectRestorePreservesRegistrationAndWorkspaceRepos(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitetest.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	row := domain.ProjectRecord{ID: "archived-workspace", Path: t.TempDir(), DisplayName: "Original workspace", Kind: domain.ProjectKindWorkspace, RegisteredAt: time.Now().UTC(), ArchivedAt: time.Now().UTC()}
	row.Config.SessionPrefix = "kept"
	repos := []domain.WorkspaceRepoRecord{{ProjectID: domain.ProjectID(row.ID), Name: "child", RelativePath: "child", RepoOriginURL: "https://example.com/child.git", RegisteredAt: time.Now().UTC()}}
	if err := st.UpsertWorkspaceProject(ctx, row, repos); err != nil {
		t.Fatal(err)
	}
	before, _, _ := st.GetProject(ctx, row.ID)
	beforeRepos, _ := st.ListWorkspaceRepos(ctx, row.ID)
	m := project.New(st)
	list, err := m.ListArchived(ctx)
	if err != nil || len(list) != 1 || list[0].ArchivedAt == nil || list[0].Kind != domain.ProjectKindWorkspace {
		t.Fatalf("archive = %+v, %v", list, err)
	}
	if _, err := m.Restore(ctx, domain.ProjectID(row.ID)); err != nil {
		t.Fatal(err)
	}
	after, _, _ := st.GetProject(ctx, row.ID)
	before.ArchivedAt = time.Time{}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("registration changed: before=%+v after=%+v", before, after)
	}
	afterRepos, _ := st.ListWorkspaceRepos(ctx, row.ID)
	if !reflect.DeepEqual(beforeRepos, afterRepos) {
		t.Fatal("workspace repositories changed")
	}
	if list, err := m.ListArchived(ctx); err != nil || len(list) != 0 {
		t.Fatalf("archive after restore = %+v, %v", list, err)
	}
	if _, err := m.Restore(ctx, domain.ProjectID(row.ID)); err != nil {
		t.Fatalf("idempotent restore: %v", err)
	}
}

func TestArchivedProjectRestoreConflictMissingPathAndValidation(t *testing.T) {
	ctx := context.Background()
	st, err := sqlitetest.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	path := filepath.Join(t.TempDir(), "missing")
	for _, row := range []domain.ProjectRecord{
		{ID: "archived", Path: path, ArchivedAt: time.Now(), Kind: domain.ProjectKindSingleRepo},
		{ID: "active", Path: path, Kind: domain.ProjectKindSingleRepo},
	} {
		if err := st.UpsertProject(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	m := project.New(st)
	_, err = m.Restore(ctx, "archived")
	wantCode(t, err, "PROJECT_RESTORE_CONFLICT")
	if row, _, _ := st.GetProject(ctx, "archived"); row.ArchivedAt.IsZero() {
		t.Fatal("conflict cleared archive state")
	}
	if _, err := st.ArchiveProject(ctx, "active", time.Now()); err != nil {
		t.Fatal(err)
	}
	p, err := m.Restore(ctx, "archived")
	if err != nil || !p.FolderMissing {
		t.Fatalf("missing folder = %+v, %v", p, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("restore created original path: %v", err)
	}
	_, err = m.Restore(ctx, "unknown")
	wantCode(t, err, "PROJECT_NOT_FOUND")
	_, err = m.Restore(ctx, "../invalid")
	if err == nil {
		t.Fatal("accepted invalid id")
	}
}

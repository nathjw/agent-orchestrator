//go:build ao_local

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

func TestLinkedWorkspaceReviewReadsChangesWithoutMovingTheSession(t *testing.T) {
	repo := newWorkspaceRepo(t)
	runGit(t, repo, "branch", "-M", "main")
	linked := filepath.Join(t.TempDir(), "data", "agent worktree")
	runGit(t, repo, "worktree", "add", "-b", "agent-review", linked)
	commitWorkspaceFile(t, linked, "committed.txt", "committed change\n", "agent change")
	writeWorkspaceFile(t, linked, "README.md", "linked working change\n")
	writeWorkspaceFile(t, linked, "untracked.txt", "untracked change\n")
	svc := branchViewService(repo)
	st := svc.store.(*fakeStore)
	st.sessions["agent-1"] = domain.SessionRecord{ID: "agent-1", ProjectID: "proj", Kind: domain.KindTaskAgent, TaskParentID: "ao-1", Metadata: domain.SessionMetadata{WorkspacePath: repo}}
	before := runGit(t, repo, "status", "--porcelain")
	for _, id := range []domain.SessionID{"ao-1", "agent-1"} {
		path := filepath.Join(linked, "README.md")
		resolution, err := svc.ResolveWorkspacePath(t.Context(), id, path)
		if err != nil || resolution.Kind != WorkspacePathKindLinked || resolution.Path != path {
			t.Fatalf("resolution = %+v, %v", resolution, err)
		}
		files, err := svc.GetLinkedWorkspaceFiles(t.Context(), id, path)
		if err != nil || files.Branch != "agent-review" || len(files.Manifest.Files) != 3 {
			t.Fatalf("linked review = %+v, %v", files, err)
		}
		for _, file := range files.Manifest.Files {
			if !strings.HasPrefix(file.Path, linked+string(filepath.Separator)) {
				t.Fatalf("file lost worktree identity: %+v", file)
			}
		}
		file, err := svc.GetWorkspaceFile(t.Context(), id, path, "")
		if err != nil || file.Content != "linked working change\n" || !strings.Contains(file.Diff, "+linked working change") || file.Editable || file.Path != path {
			t.Fatalf("linked file = %+v, %v", file, err)
		}
		for _, side := range []WorkspaceFileBlobSide{WorkspaceBlobBefore, WorkspaceBlobAfter} {
			revision, err := svc.GetWorkspaceFileRevision(t.Context(), id, path, WorkspaceDiffCombined, side, file.WorkspaceVersion, "")
			if err != nil || !revision.Exists || revision.Path != path {
				t.Fatalf("linked revision (%s) = %+v, %v", side, revision, err)
			}
		}
		_, err = svc.UpdateWorkspaceFile(t.Context(), id, UpdateWorkspaceFileInput{Path: path, Content: "must not write", ExpectedFileFingerprint: file.FileFingerprint})
		assertAPIErrorCode(t, err, "INVALID_WORKSPACE_PATH")
		if st.sessions[id].Metadata.WorkspacePath != repo {
			t.Fatal("review moved the session workspace")
		}
	}
	if after := runGit(t, repo, "status", "--porcelain"); before != after {
		t.Fatal("linked review changed the main checkout")
	}
	data, err := os.ReadFile(filepath.Join(linked, "README.md"))
	if err != nil || string(data) != "linked working change\n" {
		t.Fatal("linked review wrote to the worktree")
	}
}

func TestLinkedWorkspaceReviewRejectsOtherRepositoriesAndSymlinkEscapes(t *testing.T) {
	repo := newWorkspaceRepo(t)
	linked := filepath.Join(t.TempDir(), "data", "agent\nworktree")
	runGit(t, repo, "worktree", "add", "-b", "agent-review", linked)
	svc := branchViewService(repo)
	other := newWorkspaceRepo(t)
	for _, path := range []string{filepath.Join(other, "README.md"), "/etc/passwd", filepath.Join(linked+"-sibling", "README.md")} {
		resolution, err := svc.ResolveWorkspacePath(t.Context(), "ao-1", path)
		if err != nil || resolution.Kind != WorkspacePathKindOutside {
			t.Fatalf("outside resolution = %+v, %v", resolution, err)
		}
		if _, err := svc.GetWorkspaceFile(t.Context(), "ao-1", path, ""); err == nil {
			t.Fatalf("read an unrelated path: %s", path)
		}
		if _, err := svc.GetLinkedWorkspaceFiles(t.Context(), "ao-1", path); err == nil {
			t.Fatalf("listed an unrelated worktree: %s", path)
		}
	}
	link := filepath.Join(linked, "escape")
	if err := os.Symlink(other, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, file := range []string{"README.md", "not-created-yet.txt"} {
		path := filepath.Join(link, file)
		resolution, err := svc.ResolveWorkspacePath(t.Context(), "ao-1", path)
		if err != nil || resolution.Kind != WorkspacePathKindOutside {
			t.Fatalf("symlink escaped confinement: %+v, %v", resolution, err)
		}
		if _, err := svc.GetWorkspaceFile(t.Context(), "ao-1", path, ""); err == nil {
			t.Fatal("read outside through linked-worktree symlink")
		}
	}
	// NUL-delimited Git output must handle newlines in real worktree names.
	path := filepath.Join(linked, "README.md")
	if resolution, err := svc.ResolveWorkspacePath(t.Context(), "ao-1", path); err != nil || resolution.Kind != WorkspacePathKindLinked {
		t.Fatalf("newline worktree = %+v, %v", resolution, err)
	}
	runGit(t, repo, "worktree", "remove", "--force", linked)
	if _, err := svc.GetWorkspaceFile(t.Context(), "ao-1", path, ""); err == nil {
		t.Fatal("stale registration still granted file access")
	}
}

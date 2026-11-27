package session

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

type linkedWorkspace struct {
	root, branch, rel string
}

// linkedWorkspaceForPath grants read access only to a live Git worktree listed
// by this session's own repository. Neither /data nor an arbitrary path prefix
// is trusted. Revalidate registration and common Git ownership on every read.
func (s *Service) linkedWorkspaceForPath(ctx context.Context, rec domain.SessionRecord, target string) (linkedWorkspace, bool, error) {
	if !localprofile.Enabled || !filepath.IsAbs(target) || isStandaloneScratchWorkspace(rec) {
		return linkedWorkspace{}, false, nil
	}
	common, _, _, valid := readGitHead(rec.Metadata.WorkspacePath)
	if !valid {
		return linkedWorkspace{}, false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, truncated, err := gitWorkspaceOutputCapped(ctx, rec.Metadata.WorkspacePath, 1<<20, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return linkedWorkspace{}, false, err
	}
	if truncated {
		return linkedWorkspace{}, false, apierr.Invalid("WORKTREE_LIST_TOO_LARGE", "This repository has too many worktrees to resolve safely", nil)
	}
	for _, record := range strings.Split(out, "\x00\x00") {
		var root string
		for _, field := range strings.Split(record, "\x00") {
			if strings.HasPrefix(field, "worktree ") {
				root = strings.TrimPrefix(field, "worktree ")
				break
			}
		}
		if root == "" || resolveInFilesystemOrder(root) == resolveInFilesystemOrder(rec.Metadata.WorkspacePath) {
			continue
		}
		rel, inside := relativeWithinRoot(root, target)
		if !inside {
			continue
		}
		candidate, branch, _, ok := readGitHead(root)
		if !ok || resolveInFilesystemOrder(candidate) != resolveInFilesystemOrder(common) {
			continue
		}
		return linkedWorkspace{root: root, branch: branch, rel: rel}, true, nil
	}
	return linkedWorkspace{}, false, nil
}

// LinkedWorkspaceFiles is an explicit read-only review of a linked checkout.
// It neither changes the session's workspace nor reads unrelated repositories.
type LinkedWorkspaceFiles struct {
	Branch   string
	Manifest WorkspaceManifest
}

// GetLinkedWorkspaceFiles reads a file manifest from a registered linked worktree.
func (s *Service) GetLinkedWorkspaceFiles(ctx context.Context, id domain.SessionID, rawPath string) (LinkedWorkspaceFiles, error) {
	rec, err := s.sessionWorkspaceRecord(ctx, id)
	if err != nil {
		return LinkedWorkspaceFiles{}, err
	}
	if strings.TrimSpace(rawPath) == "" || !filepath.IsAbs(expandHomePath(rawPath)) {
		return LinkedWorkspaceFiles{}, apierr.Invalid("INVALID_WORKSPACE_PATH", "An absolute linked-worktree file path is required", nil)
	}
	linked, found, err := s.linkedWorkspaceForPath(ctx, rec, expandHomePath(strings.TrimSpace(rawPath)))
	if err != nil {
		return LinkedWorkspaceFiles{}, err
	}
	if !found {
		return LinkedWorkspaceFiles{}, apierr.NotFound("LINKED_WORKTREE_NOT_FOUND", "The path is not inside a registered worktree of this session's repository")
	}
	project, projectOK, err := s.sessionProject(ctx, rec)
	if err != nil {
		return LinkedWorkspaceFiles{}, err
	}
	resolve := func(rctx context.Context) workspaceCompareTarget {
		return resolveWorkspaceCompare(rctx, linked.root, rec.Metadata.DiffBaseSHA, rec.Metadata.DiffBaseRef, defaultBranchForProject(project, projectOK), nil)
	}
	manifest, err := s.gitWorkspaceManifest(ctx, id, linked.root, "", nil, resolve, true)
	if err != nil {
		return LinkedWorkspaceFiles{}, err
	}
	// Absolute identities prevent a linked file being substituted with a file
	// of the same name in the session checkout. Every file read rechecks Git.
	for i := range manifest.Files {
		manifest.Files[i].Path = filepath.Join(linked.root, filepath.FromSlash(manifest.Files[i].Path))
		manifest.Files[i].Editable = false
	}
	return LinkedWorkspaceFiles{Branch: linked.branch, Manifest: manifest}, nil
}

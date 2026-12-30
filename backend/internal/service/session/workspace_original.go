package session

import (
	"context"
	"encoding/base64"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// workspaceOriginal is the opt-in, byte-preserving form of a revision read.
// Both fingerprints are required: the manifest limits membership and the
// detail binds the patch (including mutable bytes omitted from its preview).
func (s *Service) workspaceOriginal(ctx context.Context, id domain.SessionID, in WorkspaceSelectionRevisionInput) (WorkspaceFileRevision, error) {
	stale := apierr.Conflict("WORKSPACE_SNAPSHOT_STALE", "The selected file version is unavailable", nil)
	invalid := apierr.Invalid("INVALID_WORKSPACE_ORIGINAL", "Select one changed file and a pinned comparison side", nil)
	rel, err := cleanWorkspaceRelativePath(in.Path)
	if err != nil || rel != in.Path || in.ExpectedEntryFingerprint == "" || in.ExpectedFileFingerprint == "" ||
		in.Side != WorkspaceBlobBefore && in.Side != WorkspaceBlobAfter || in.Scope != "" || in.CommitSHA != "" || len(in.CommitSHAs) != 0 {
		return WorkspaceFileRevision{}, invalid
	}
	var selection WorkspaceCommitSelection
	var files []WorkspaceFileSummary
	version := in.WorkspaceVersion
	if in.Snapshot {
		if in.View.PRNumber <= 0 || in.View.SourceURL == "" || in.View.Branch != "" || version != "" ||
			!fullCommitSHA.MatchString(in.View.ExpectedTipSHA) || !fullCommitSHA.MatchString(in.View.ExpectedBaseSHA) {
			return WorkspaceFileRevision{}, invalid
		}
		selection, err = s.snapshotSelection(ctx, id, in)
		if err != nil {
			return WorkspaceFileRevision{}, err
		}
		files = selection.Files
		version = hashWorkspaceReviewValue(selection.root, selection.before, selection.after)
	} else {
		if !in.View.checkedOut() || version == "" || in.View.ExpectedTipSHA != "" {
			return WorkspaceFileRevision{}, invalid
		}
		current, err := s.workspaceDiffManifest(ctx, id, version)
		if err != nil {
			return WorkspaceFileRevision{}, err
		}
		if version != current.WorkspaceVersion {
			return WorkspaceFileRevision{}, stale
		}
		files = current.Files
	}
	var entry WorkspaceFileSummary
	for _, f := range files {
		if f.Path == rel && f.FileFingerprint == in.ExpectedEntryFingerprint {
			entry = f
			break
		}
	}
	if entry.Path == "" || entry.Status == WorkspaceFileUnmodified ||
		in.Side == WorkspaceBlobBefore && entry.Status == WorkspaceFileAdded ||
		in.Side == WorkspaceBlobAfter && entry.Status == WorkspaceFileDeleted {
		return WorkspaceFileRevision{}, stale
	}
	var file WorkspaceFileDetail
	if in.Snapshot {
		file, err = snapshotFile(ctx, id, rel, selection)
	} else {
		file, err = s.GetWorkspaceFile(ctx, id, rel, "")
	}
	if err != nil {
		return WorkspaceFileRevision{}, err
	}
	if file.FileFingerprint != in.ExpectedFileFingerprint || file.Path != entry.Path || file.Status != entry.Status || file.PreviousPath != entry.PreviousPath {
		return WorkspaceFileRevision{}, stale
	}
	result := WorkspaceFileRevision{SessionID: id, Path: rel, Side: in.Side, WorkspaceVersion: version, Encoding: "utf-8", OriginalPath: rel, FileFingerprint: file.FileFingerprint}
	data, size := file.original, file.Size
	if in.Side == WorkspaceBlobBefore {
		if file.PreviousPath != "" {
			result.OriginalPath = file.PreviousPath
		}
		root, base, path := selection.root, selection.before, result.OriginalPath
		if !in.Snapshot {
			root, base, path, err = s.originalBase(ctx, id, in, result.OriginalPath)
			if err != nil {
				return WorkspaceFileRevision{}, err
			}
		}
		var exists, truncated bool
		data, size, exists, truncated, err = readGitRevision(ctx, root, base+":"+path)
		if err != nil {
			return WorkspaceFileRevision{}, err
		}
		if !exists || truncated {
			return WorkspaceFileRevision{}, stale
		}
	}
	if data == nil || int64(len(data)) != size || size > maxWorkspaceRevisionBytes {
		return WorkspaceFileRevision{}, stale
	}
	result, err = completeWorkspaceFileRevision(result, data, size, true, false, in.ExpectedRevision)
	if err != nil {
		return WorkspaceFileRevision{}, err
	}
	if result.Binary {
		result.MediaType = "application/octet-stream"
		result.Encoding = "base64"
		result.Content = base64.StdEncoding.EncodeToString(data)
	}
	return result, nil
}

// Resolve the selected repository's old name, then freeze even a HEAD
// fallback to the SHA shown on the phone before issuing any Git read.
func (s *Service) originalBase(ctx context.Context, id domain.SessionID, in WorkspaceSelectionRevisionInput, originalPath string) (root, base, path string, err error) {
	target, err := s.resolveWorkspaceFileTarget(ctx, id, in.Path)
	if err != nil {
		return "", "", "", err
	}
	if target.scratch || target.linked {
		return "", "", "", apierr.NotFound("WORKSPACE_BASE_UNAVAILABLE", "No repository base for this file")
	}
	root, base, path = target.root, target.compare.gitBase(), target.rel
	if base == "HEAD" {
		base, _ = gitRevision(ctx, root, base)
	}
	if previous := target.changes.previous[target.rel]; previous != "" {
		path = previous
	}
	if !fullCommitSHA.MatchString(base) || base != in.View.ExpectedBaseSHA || joinWorkspaceRelative(target.prefix, path) != originalPath {
		return "", "", "", apierr.Conflict("WORKSPACE_SNAPSHOT_STALE", "The selected base has changed", nil)
	}
	return root, base, path, nil
}

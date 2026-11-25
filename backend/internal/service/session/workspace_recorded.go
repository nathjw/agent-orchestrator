package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/localprofile"
)

type recordedFileChange struct {
	Path           string  `json:"path"`
	Status         string  `json:"status"`
	Patch          string  `json:"patch"`
	OldText        *string `json:"oldText"`
	NewText        *string `json:"newText"`
	Additions      int     `json:"additions"`
	Deletions      int     `json:"deletions"`
	PatchTruncated bool    `json:"patchTruncated"`
	version        string
}

// Outside a standalone scratch directory, expose only a stored structured edit.
// No file named by the edit is opened, even if it was replaced with a symlink.
func (s *Service) recordedWorkspaceChange(ctx context.Context, id domain.SessionID, rawPath string) (recordedFileChange, bool, error) {
	if !localprofile.Enabled || !filepath.IsAbs(expandHomePath(rawPath)) {
		return recordedFileChange{}, false, nil
	}
	rec, err := s.sessionWorkspaceRecord(ctx, id)
	if err != nil {
		return recordedFileChange{}, false, err
	}
	if !isStandaloneScratchWorkspace(rec) {
		return recordedFileChange{}, false, nil
	}
	if _, inside := relativeWithinRoot(rec.Metadata.WorkspacePath, expandHomePath(rawPath)); inside {
		return recordedFileChange{}, false, nil
	}
	reader, ok := s.store.(interface {
		SessionRecordedFileChange(context.Context, domain.SessionID, string) (domain.ConversationActivity, bool, error)
	})
	if !ok {
		return recordedFileChange{}, false, nil
	}
	activity, found, err := reader.SessionRecordedFileChange(ctx, id, rawPath)
	if err != nil || !found {
		return recordedFileChange{}, false, err
	}
	var payload struct {
		Files []recordedFileChange `json:"files"`
	}
	if len(activity.Detail) > 4<<20 {
		return recordedFileChange{}, false, nil
	}
	if err := json.Unmarshal(activity.Detail, &payload); err != nil {
		return recordedFileChange{}, false, err
	}
	for _, change := range payload.Files {
		if change.Path == rawPath {
			change.version = "recorded:" + activity.ID + ":" + activity.UpdatedAt.UTC().Format(time.RFC3339Nano)
			return change, true, nil
		}
	}
	return recordedFileChange{}, false, nil
}

func (change recordedFileChange) detail(id domain.SessionID) WorkspaceFileDetail {
	content, truncated := recordedText(change.NewText, maxWorkspaceFileBytes)
	patch, patchTruncated := recordedText(&change.Patch, maxWorkspaceDiffBytes)
	status := WorkspaceFileStatus(change.Status)
	switch status {
	case WorkspaceFileAdded, WorkspaceFileDeleted, WorkspaceFileModified, WorkspaceFileRenamed:
	default:
		status = WorkspaceFileModified
	}
	detail := finalizeWorkspaceFileDetail(WorkspaceFileDetail{
		SessionID: id, Path: change.Path, Status: status,
		Additions: max(0, change.Additions), Deletions: max(0, change.Deletions),
		Content: content, Size: int64(len(content)), Binary: strings.ContainsRune(content, 0),
		Deleted: status == WorkspaceFileDeleted, ContentTruncated: truncated && status != WorkspaceFileDeleted,
		Diff: patch, DiffTruncated: change.PatchTruncated || patchTruncated,
		Historical: true,
	})
	detail.WorkspaceVersion = change.version
	detail.Editable = false
	return detail
}

func recordedText(text *string, limit int) (string, bool) {
	if text == nil {
		return "", true
	}
	if len(*text) <= limit {
		return *text, false
	}
	cut := (*text)[:limit]
	for cut != "" && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut, true
}

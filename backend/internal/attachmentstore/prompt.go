package attachmentstore

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const MaxPreviewBytes = 16 << 20

// PromptFile is captured from the upload, never imported from a worktree.
// Saved binds the original name, type and bytes using the queue's fingerprint format.
type PromptFile struct {
	// On the first workflow file, the end of the launch brief before appended instructions.
	BriefBytes int `json:",omitempty"`
	Path       string
	Saved      domain.WorkQueueAttachment
}

func Uploaded(path, name, mime, ext string, data []byte) PromptFile {
	if name == "" || len(name) > 255 || strings.ContainsAny(name, "/\\\r\n\x00") {
		name = strings.TrimPrefix(path, WorkspaceDir+"/")
		if name == "" {
			name = "Image" + ext
		}
	}
	if mime == "" || len(mime) > 255 {
		mime = http.DetectContentType(data)
	}
	return PromptFile{Path: path, Saved: domain.WorkQueueAttachment{
		Name: name, MimeType: mime, Bytes: int64(len(data)), Path: domain.WorkQueueAttachmentPath(data, name, mime, ext),
	}}
}

// Like render files, receipts live and die with the session but their prefix
// excludes them from projection, import and workspace file access.
func receiptName(owner domain.SessionRecord, key, text string) string {
	b, _ := json.Marshal([]any{owner.ID, owner.ProjectID, owner.CreatedAt.UTC(), key, text})
	return fmt.Sprintf("prompt-%x.json", sha256.Sum256(b))
}

func (s *Store) SavePrompt(ctx context.Context, owner domain.SessionRecord, key, text string, files []PromptFile) error {
	if validateSessionID(owner.ID) != nil || owner.CreatedAt.IsZero() || key == "" || len(files) == 0 || len(files) > MaxFiles {
		return fs.ErrInvalid
	}
	data, err := json.Marshal(files)
	if err != nil {
		return err
	}
	return s.writeCanonical(ctx, owner.ID, receiptName(owner, key, text), data)
}

func (s *Store) Prompt(ctx context.Context, owner domain.SessionRecord, key, text string) []PromptFile {
	if s.dataDir == "" || validateSessionID(owner.ID) != nil || key == "" || owner.CreatedAt.IsZero() {
		return nil
	}
	root, err := s.openCanonicalSession(ctx, owner.ID, false)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	f, info, err := openRegularFile(ctx, root, receiptName(owner, key, text))
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	var files []PromptFile
	if info.Size() > 32<<10 || json.NewDecoder(io.LimitReader(f, 32<<10)).Decode(&files) != nil || len(files) > MaxFiles {
		return nil
	}
	return files
}

// ReadPrompt never falls back to a mutable workspace or another owner.
func (s *Store) ReadPrompt(ctx context.Context, id domain.SessionID, file PromptFile) ([]byte, error) {
	name, ok := NameFromWorkspacePath(file.Path)
	if !ok || file.Saved.Bytes <= 0 || file.Saved.Bytes > MaxPreviewBytes {
		return nil, fs.ErrInvalid
	}
	f, info, err := s.Open(ctx, id, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if info.Size() != file.Saved.Bytes {
		return nil, fs.ErrInvalid
	}
	return io.ReadAll(io.LimitReader(contextReader{ctx: ctx, reader: f}, file.Saved.Bytes+1))
}

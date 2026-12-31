package workqueue

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/apierr"
)

// AttachmentInput either uploads bytes or retains a saved item-owned reference.
// The HTTP boundary validates and decodes new uploads using the chat limits.
type AttachmentInput struct {
	Name     string `json:"name,omitempty" maxLength:"255"`
	MimeType string `json:"mimeType,omitempty" maxLength:"255"`
	Data     string `json:"data,omitempty"`
	Path     string `json:"path,omitempty" maxLength:"255"`
	Content  []byte `json:"-"`
	Ext      string `json:"-"`
}

func (s *Service) saveAttachments(ctx context.Context, id string, saved []domain.WorkQueueAttachment, input *[]AttachmentInput) ([]domain.WorkQueueAttachment, error) {
	if input == nil {
		return saved, nil
	}
	if len(*input) > attachmentstore.MaxFiles {
		return nil, invalid(fmt.Errorf("you can attach up to 8 files"))
	}
	out := make([]domain.WorkQueueAttachment, 0, len(*input))
	var total int64
	seen := make(map[string]bool, len(*input))
	for _, a := range *input {
		var descriptor domain.WorkQueueAttachment
		if a.Path != "" {
			if a.Data != "" {
				return nil, invalid(fmt.Errorf("choose an uploaded file or a saved attachment"))
			}
			for _, old := range saved {
				if old.Path == a.Path {
					descriptor = old
					break
				}
			}
			if descriptor.Path == "" {
				return nil, invalid(fmt.Errorf("attachment does not belong to this work item"))
			}
		} else {
			if s.d.Attachments == nil {
				return nil, fmt.Errorf("queue attachment storage is unavailable")
			}
			if len(a.Content) == 0 || len(a.Content) > attachmentstore.MaxFileBytes || a.Ext == "" || len(a.Name) > 255 || len(a.MimeType) > 255 {
				return nil, invalid(fmt.Errorf("invalid work item attachment"))
			}
			name := domain.WorkQueueAttachmentPath(a.Content, a.Name, a.MimeType, a.Ext)
			descriptor = domain.WorkQueueAttachment{Path: name, Name: a.Name, MimeType: strings.ToLower(strings.TrimSpace(a.MimeType)), Bytes: int64(len(a.Content))}
			if descriptor.Name == "" {
				descriptor.Name = name
			}
		}

		if seen[descriptor.Path] {
			return nil, invalid(fmt.Errorf("the same file is attached more than once; remove a duplicate before saving"))
		}
		seen[descriptor.Path] = true
		total += descriptor.Bytes
		if total > 100<<20 {
			return nil, invalid(fmt.Errorf("attachments must total under 100 MB"))
		}
		out = append(out, descriptor)
	}
	// Validate the complete list before writing any new bytes. Content-addressed
	// names make create retries safe without overwriting an earlier attachment.
	for index, a := range *input {
		if a.Path != "" {
			continue
		}
		err := s.d.Attachments.ForWorkQueue().PutCanonical(ctx, domain.SessionID(id), out[index].Path, a.Content)
		if err != nil && !errors.Is(err, attachmentstore.ErrExists) {
			return nil, fmt.Errorf("save work item attachment: %w", err)
		}
	}
	return out, nil
}

// Fixed stripes serialize create/edit/delete file ownership without retaining
// a lock for every historical item. Scheduler claims remain SQL-revision fenced.
func (s *Service) lockAttachmentOwner(id string) func() {
	hash := sha256.Sum256([]byte(id))
	lock := &s.attachmentLocks[int(hash[0])%len(s.attachmentLocks)]
	lock.Lock()
	return lock.Unlock
}

func (s *Service) pruneAttachments(ctx context.Context, project domain.ProjectID, id string) error {
	if s.d.Attachments == nil {
		return nil
	}
	// Cleanup must survive an upload/request cancellation. Re-read committed
	// ownership: an edit may have lost its revision race to a scheduler claim.
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	item, found, err := s.d.Store.GetWorkQueueItem(cleanupCtx, id)
	if err != nil {
		return fmt.Errorf("read queue attachment ownership: %w", err)
	}
	if found && item.ProjectID != project {
		return nil
	}
	var keep []string
	if found {
		for _, a := range item.Attachments {
			keep = append(keep, a.Path)
		}
	}
	if err := s.d.Attachments.ForWorkQueue().PruneCanonical(cleanupCtx, domain.SessionID(id), keep); err != nil {
		return fmt.Errorf("clean queue attachments: %w", err)
	}
	return nil
}

// AttachmentReview pins a file from one full item read, including its incarnation.
type AttachmentReview struct {
	Original     bool      `query:"original,omitempty" description:"Request original bytes even for large files without preview support."`
	CreatedAt    time.Time `query:"createdAt" required:"true" description:"Exact item creation timestamp from getWorkQueueItem."`
	Revision     int64     `query:"revision" required:"true" minimum:"1" description:"Reviewed item revision."`
	AttachmentID string    `query:"attachmentId" required:"true" maxLength:"255" description:"Opaque path value from this item's saved attachment descriptor."`
}

type AttachmentSnapshot struct {
	Content     []byte
	Stream      *attachmentstore.Preview
	Fingerprint string
}

const maxBufferedAttachmentBytes = 16 << 20

var savedAttachmentID = regexp.MustCompile(`^attachment-[0-9a-f]{64}\.[a-zA-Z0-9_-]+(\.[a-zA-Z0-9_-]+)*$`)

// ReadAttachment snapshots queue-owned bytes without ensuring a queue, staging
// a file or consulting a lead. Recheck ownership after I/O since even an
// admission that retains every file can invalidate the reviewed revision.
func (s *Service) ReadAttachment(ctx context.Context, project domain.ProjectID, id string, review AttachmentReview) (AttachmentSnapshot, error) {
	var empty AttachmentSnapshot
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if project == "" || id == "" || review.CreatedAt.IsZero() || review.Revision < 1 ||
		len(review.AttachmentID) > 255 || !savedAttachmentID.MatchString(review.AttachmentID) {
		return empty, apierr.Invalid("INVALID_ATTACHMENT_REVIEW", "Provide a saved attachment and its reviewed work item", nil)
	}
	if _, err := s.checkProject(ctx, project, false); err != nil {
		return empty, err
	}
	missing := apierr.NotFound("WORK_QUEUE_ATTACHMENT_NOT_FOUND", "Saved attachment is unavailable")
	lookup := func() (domain.WorkQueueAttachment, error) {
		item, err := s.Item(ctx, project, id)
		if err != nil {
			return domain.WorkQueueAttachment{}, err
		}
		if item.ID != id {
			return domain.WorkQueueAttachment{}, missing
		}
		if item.Revision != review.Revision || !item.CreatedAt.Equal(review.CreatedAt) {
			return domain.WorkQueueAttachment{}, changed(domain.ErrWorkQueueConflict)
		}
		for _, file := range item.Attachments {
			if file.Path == review.AttachmentID {
				return file, nil
			}
		}
		return domain.WorkQueueAttachment{}, missing
	}
	file, err := lookup()
	if err != nil {
		return empty, err
	}
	if file.Bytes > attachmentstore.MaxFileBytes {
		return empty, apierr.Invalid("WORK_QUEUE_ATTACHMENT_TOO_LARGE", "Saved attachment exceeds the host file limit", nil)
	}
	fileError := func(cause error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Pruning the last file can invalidate an open owner directory,
		// so even a generic I/O error can be the result of a committed edit.
		if _, err := lookup(); err != nil {
			return err
		}
		if errors.Is(cause, fs.ErrNotExist) {
			return missing
		}
		return cause
	}
	stale := apierr.Conflict("WORK_QUEUE_ATTACHMENT_CHANGED", "Saved attachment no longer matches the reviewed file", nil)
	if file.Bytes > maxBufferedAttachmentBytes {
		stream, err := s.d.Attachments.ForWorkQueue().OpenPreview(ctx, domain.SessionID(id), file.Path, file)
		if errors.Is(err, fs.ErrInvalid) {
			return empty, stale
		}
		if err != nil {
			return empty, fileError(err)
		}
		current, err := lookup()
		if err != nil || current != file {
			stream.Close()
			if err != nil {
				return empty, err
			}
			return empty, stale
		}
		if review.Original || stream.UTF8Text {
			return AttachmentSnapshot{Stream: stream, Fingerprint: stream.Fingerprint}, nil
		}
		switch stream.Type {
		case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf", "application/zip":
			return AttachmentSnapshot{Stream: stream, Fingerprint: stream.Fingerprint}, nil
		default:
			stream.Close()
			return empty, apierr.Invalid("WORK_QUEUE_ATTACHMENT_TOO_LARGE", "Only supported UTF-8 text, media and ZIP files can exceed 16 MiB", nil)
		}
	}
	f, info, err := s.d.Attachments.ForWorkQueue().Open(ctx, domain.SessionID(id), file.Path)
	if err != nil {
		return empty, fileError(err)
	}
	defer func() { _ = f.Close() }()
	if file.Bytes <= 0 || info.Size() != file.Bytes {
		return empty, stale
	}
	data, err := readAttachmentBytes(ctx, f, file.Bytes)
	if err != nil {
		return empty, fileError(err)
	}
	fingerprint, ok := file.VerifiedFingerprint(data)
	if !ok {
		return empty, stale
	}
	current, err := lookup()
	if err != nil {
		return empty, err
	}
	if current != file {
		return empty, stale
	}
	return AttachmentSnapshot{Content: data, Fingerprint: fingerprint}, nil
}

func readAttachmentBytes(ctx context.Context, r io.Reader, size int64) ([]byte, error) {
	// Read one byte past the declared length to reject growth during the read.
	data := make([]byte, size+1)
	n := 0
	for n < len(data) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		count, err := r.Read(data[n:min(n+64*1024, len(data))])
		n += count
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return data[:n], nil
}

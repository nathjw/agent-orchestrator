package workqueue

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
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
	if len(*input) > 8 {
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
			hash := sha256.Sum256(a.Content)
			identity := sha256.Sum256([]byte(fmt.Sprintf("%x:%s:%s", hash, a.Name, a.MimeType)))
			name := fmt.Sprintf("attachment-%x%s", identity, a.Ext)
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

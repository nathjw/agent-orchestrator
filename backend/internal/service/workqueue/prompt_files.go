package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
)

// PromptFiles joins the actual launch envelope, frozen item and recorded opening.
// The session's canonical copy must still match this saved key on each read.
func (s *Service) PromptFiles(ctx context.Context, owner domain.SessionRecord, msg domain.ConversationMessage) ([]attachmentstore.PromptFile, string, string) {
	meta := msg.MessageMetadata
	if owner.Kind != domain.KindWorker || owner.TaskParentID != "" || owner.ProjectID == "" || meta == nil ||
		meta.SourceKind != domain.MessageSourceQueue || meta.Intent != domain.MessageIntentTaskStartRequest || meta.WorkItemID == "" ||
		meta.RequestID != domain.WorkQueueLeadRequestID(meta.WorkItemID) || msg.ClientMessageID != domain.CoordinationWorkDeliveryID(meta.RequestID) ||
		owner.ClientRequestID != msg.ClientMessageID {
		return nil, "", ""
	}
	// The first provider input receipt invalidates the queue notice once,
	// without changing its text. Reject edits and any other revision.
	if msg.Revision != 0 {
		p := msg.Presentation
		if msg.Revision != 1 || p == nil || p.Delivery.Evidence != "provider_input_receipt" ||
			p.Delivery.ProcessedAt == nil || !msg.UpdatedAt.Equal(*p.Delivery.ProcessedAt) {
			return nil, "", ""
		}
	}
	store, ok := s.d.Store.(interface {
		GetCoordinationWork(context.Context, string) (domain.CoordinationWork, bool, error)
	})
	if !ok {
		return nil, "", ""
	}
	item, err := s.Item(ctx, owner.ProjectID, meta.WorkItemID)
	if err != nil || item.ID != meta.WorkItemID || item.CreatedAt.IsZero() || item.Revision < 1 || item.Draft || item.State == "pending" ||
		item.LeadSessionID != owner.ID || item.OrchestratorID == "" || len(item.Attachments) == 0 || len(item.Attachments) > attachmentstore.MaxFiles {
		return nil, "", ""
	}
	work, found, err := store.GetCoordinationWork(ctx, meta.RequestID)
	var input coordination.Input
	if err != nil || !found || work.ID != meta.RequestID || work.RequestHash != owner.ClientRequestHash ||
		fmt.Sprintf("%x", sha256.Sum256([]byte(work.PayloadJSON))) != work.RequestHash ||
		work.Operation != "spawn" || work.CallerSessionID != item.OrchestratorID || work.TargetSessionID != owner.ID ||
		json.Unmarshal([]byte(work.PayloadJSON), &input) != nil || input.RequestID != meta.RequestID ||
		input.Spawn == nil || input.Spawn.ProjectID != owner.ProjectID || input.Message != input.Spawn.Prompt ||
		!strings.HasPrefix(input.Spawn.Prompt, item.Prompt+"\n\n") || !strings.HasPrefix(msg.Text, input.Spawn.Prompt) ||
		(msg.Text != input.Message && input.Spawn.WorkflowRef == "") {
		return nil, "", ""
	}
	files := make([]attachmentstore.PromptFile, len(item.Attachments))
	for i, a := range item.Attachments {
		if !savedAttachmentID.MatchString(a.Path) {
			return nil, "", ""
		}
		files[i] = attachmentstore.PromptFile{Path: fmt.Sprintf("%s/attachment-%d%s", attachmentstore.WorkspaceDir, i+1, filepath.Ext(a.Path)), Saved: a}
	}
	return files, input.Spawn.Prompt, fmt.Sprintf("%s/%s/%d", item.ID, item.CreatedAt.UTC(), item.Revision)
}

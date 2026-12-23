package sessionmanager

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

const queueAgentDraftPrompt = "## Work proposals\n\nBefore proposing or editing queue drafts, read `ao guide queue`. Only a person approves execution; do not edit executable briefs or bypass revision/ownership fences."

const queueSupervisorPrompt = "## Queue supervision\n\nBefore acting on queue notices read `ao guide queue`. Inspect the saved milestone and guide the existing lead; do not create duplicate/replacement leads. A completed turn is not a completed item. Respect Stop/cancel; the daemon owns bounded retries and optional merging."

func (m *Manager) queueWorkflowPrompt(ctx context.Context, kind domain.SessionKind, project domain.ProjectID, session domain.SessionID) (string, error) {
	if kind == domain.KindOrchestrator && project != "" {
		return queueSupervisorPrompt, nil
	}
	if kind != domain.KindWorker || project == "" {
		return "", nil
	}
	store, ok := m.store.(interface {
		WorkQueueItemForSession(context.Context, domain.SessionID) (domain.WorkQueueItem, bool, error)
	})
	if !ok {
		return "", nil
	}
	item, found, err := store.WorkQueueItemForSession(ctx, session)
	if err != nil || !found {
		return "", err
	}
	if item.ProjectID != project || item.State != "in_progress" || item.CancelRequested {
		return "", nil
	}
	return domain.WorkQueueWorkflowInstructions(item), nil
}

// Resolve only the queue lead's durable create identity. Task agents, arbitrary
// sessions and foreign project/orchestrator identities gain no file access.
func (m *Manager) queueSpawnAttachments(ctx context.Context, cfg ports.SpawnConfig) ([]ports.SpawnAttachment, error) {
	id, queueLead := strings.CutPrefix(cfg.ClientRequestID, "work:queue-lead-")
	if !queueLead {
		return nil, nil
	}
	store, ok := m.store.(interface {
		GetWorkQueueItem(context.Context, string) (domain.WorkQueueItem, bool, error)
	})
	if !ok {
		return nil, fmt.Errorf("queue storage unavailable")
	}
	item, found, err := store.GetWorkQueueItem(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found || item.ProjectID != cfg.ProjectID || item.OrchestratorID != cfg.ParentSessionID || cfg.Kind != domain.KindWorker || cfg.TaskParentID != "" || item.State != "in_progress" || item.CancelRequested {
		return nil, fmt.Errorf("queue attachment launch identity is no longer valid")
	}
	out := make([]ports.SpawnAttachment, 0, len(item.Attachments))
	for _, a := range item.Attachments {
		file, info, err := m.attachments.ForWorkQueue().Open(ctx, domain.SessionID(item.ID), a.Path)
		if err != nil {
			return nil, fmt.Errorf("open saved attachment: %w", err)
		}
		if info.Size() != a.Bytes || a.Bytes <= 0 || a.Bytes > attachmentstore.MaxFileBytes {
			_ = file.Close()
			return nil, fmt.Errorf("saved attachment size changed")
		}
		data, err := io.ReadAll(io.LimitReader(file, attachmentstore.MaxFileBytes+1))
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		if int64(len(data)) != a.Bytes {
			return nil, fmt.Errorf("saved attachment size changed")
		}
		if cfg.WorkflowRef != "" {
			name := a.Name
			if name == a.Path {
				name = ""
			}
			if domain.WorkQueueAttachmentPath(data, name, a.MimeType, filepath.Ext(a.Path)) != a.Path {
				return nil, fmt.Errorf("workflow attachment no longer matches the approved version")
			}
		}
		out = append(out, ports.SpawnAttachment{Ext: filepath.Ext(a.Path), Data: data})
	}
	return out, nil
}

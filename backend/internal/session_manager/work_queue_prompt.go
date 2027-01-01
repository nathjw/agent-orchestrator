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
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

const queueAgentDraftPrompt = "Queue proposals and edits require `ao guide queue`. Only mark drafts pending with explicit user authorization. Return pending work to draft before editing. Honor revisions. Never edit admitted briefs."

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
	if item.Settings.TaskType.WithDefault() != domain.TaskImplementation {
		return domain.WorkQueueWorkflowInstructions(item), nil
	}
	// A restored lead still needs its saved authority even if the first turn
	// was compacted. Do not replay the whole assignment in the system prompt.
	finish := "Leave merging to the user once ready."
	if item.Settings.AutoMerge {
		finish = "Auto merge is enabled. Only the daemon merges. After merge, follow-ups keep this grant. Unless instructed otherwise, branch afresh from the current default and claim a new PR in this namespace."
	}
	return "## Queue lead\n\nThis saved workflow authorizes you to commit, push and open/update the PR. Track new PRs with `ao session claim-pr PR --no-takeover`. Keep the existing lead. Respect Stop and cancellation. " + finish, nil
}

// Resolve only the queue lead's durable create identity. Task agents, arbitrary
// sessions and foreign project/orchestrator identities gain no file access.
func (m *Manager) queueSpawnAttachments(ctx context.Context, cfg ports.SpawnConfig) ([]ports.SpawnAttachment, error) {
	id, queueLead := strings.CutPrefix(cfg.ClientRequestID, "work:queue-lead-")
	if !queueLead {
		if cfg.WorkflowLaunch.Item != "" {
			return nil, domain.ErrWorkQueueConflict
		}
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
	if item.Settings.TaskType.WithDefault() == domain.TaskImplementation && cfg.WorkflowLaunch.Item == "" {
		return nil, domain.ErrWorkQueueConflict
	}
	if cfg.WorkflowLaunch.Item != "" {
		graphs, ok := m.store.(interface {
			WorkflowGraph(context.Context, string) (string, error)
		})
		if !ok || item.Draft || len(cfg.Attachments) != 0 || id != cfg.WorkflowLaunch.Item || item.Settings.WorkflowSnapshot != cfg.WorkflowLaunch.Snapshot || item.Settings.WorkflowRef != cfg.WorkflowRef {
			return nil, domain.ErrWorkQueueConflict
		}
		raw, err := graphs.WorkflowGraph(ctx, item.Settings.WorkflowSnapshot)
		if err != nil {
			return nil, err
		}
		plan, err := workflow.PinnedImplementation(raw, item.Settings.WorkflowSnapshot, cfg.WorkflowRef, true, item.Settings.AutoMerge)
		if err != nil {
			return nil, err
		}
		if err = plan.CheckAssignment(item.Prompt, workflow.QueueFileCount(item.Attachments)); err != nil {
			return nil, err
		}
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

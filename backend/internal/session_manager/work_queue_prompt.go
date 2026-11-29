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

const queueAgentDraftPrompt = `## Propose project work

To propose follow-up work for a person to review, use ao work-queue raise --request-id UNIQUE_ID --title TITLE --description TEXT. Use --description-file FILE for a longer brief, --attach FILE for up to 8 files (10 MiB combined), --category feature|bug|chore|other and --lane LANE_ID as needed. ao work-queue list shows this project's lane IDs. Reuse the request ID only for an exact retry. The daemon always saves an attributed draft with project defaults; only a person may approve it for execution. Authorized planning drafts in this project, including earlier sessions' drafts, may be read with ao work-queue read ITEM, partially edited with ao work-queue edit ITEM --revision REV --title TITLE or --description-file FILE, and deleted with ao work-queue delete ITEM --revision REV --yes. Read before editing/deleting. Omitted fields and attachments are preserved; use stable attachment paths for --remove-attachment or --keep-attachment, and --clear-attachments to explicitly clear. Revision conflicts require reviewing the latest state, never silently retrying. Read the work-queue command reference for attachment replacement and retry semantics. Do not rewrite executable pending/admitted/running briefs, change execution settings, promote drafts or bypass human approval.`

const queueSupervisorPrompt = `## Project queue supervision

Queue launch subscribes you to the lead's requested-turn completion automatically. A finished turn is not a finished queue item. On a queue completion/Needs attention notice, run ao work-queue inspect ITEM to check the saved target and remaining milestone; ao artifact read PATH --session SESSION reads registered reports. Guide unfinished work with ao work-queue message ITEM --request-id ID --message TEXT --delivery steer|queue. Every message subscribes to completion: steer corrects active Chat work; queue waits and supports Terminal leads. Continue the saved commit/push/PR/review workflow; the daemon handles optional Auto merge. Honour Stop/cancel and direct human restrictions. Never diagnose or delegate diagnosis of Orchestrator, daemon, reviewer, harness or transport failures. The daemon owns bounded retries; persistent application failures require human intervention. Do not send diagnostic work to the lead, manually retrigger reviews or change permissions/models to bypass a failure. Do not poll, sleep, create replacement leads or just summarize incomplete work as done. AO CLI uses the daemon-issued private transport inside the sandbox. Legacy work_queue_* MCP tools are removed: translate old startup arguments to ao work-queue launch ITEM --attempt ATTEMPT exactly; never recreate dispatched work or change its settings.`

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
		out = append(out, ports.SpawnAttachment{Ext: filepath.Ext(a.Path), Data: data})
	}
	return out, nil
}

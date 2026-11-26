package sessionmanager

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const queueSupervisorPrompt = `## Project queue supervision

Queue launch subscribes you to the lead's requested-turn completion automatically. A finished turn is not a finished queue item. On a queue completion/Needs attention notice, use work_queue_inspect to check the saved target and remaining milestone; use work_queue_read_artifact for its registered reports. If work is unfinished, use work_queue_message with a stable requestId to direct the existing lead to the next concrete step. Every message subscribes to its completion: steer corrects active Chat work; queue waits and also supports Terminal leads. Continue the saved commit/push/PR/review workflow; the daemon alone handles optional Auto merge. Honour Stop/cancel and direct human restrictions. Do not poll, sleep, create replacement leads or just summarize incomplete work as done. These AO tools run outside the shell sandbox. In Terminal mode, use the pinned ao executable from the queue notice with work-queue inspect/message instead; ao artifact read PATH --session SESSION reads reports. Do not rediscover APIs through failing shell calls.`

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

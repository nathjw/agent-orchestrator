package sessionmanager

import (
	"context"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
)

const queueSupervisorPrompt = `## Project queue supervision

Queue launch subscribes you to the lead's requested-turn completion automatically. A finished turn is not a finished queue item. On a queue completion/Needs attention notice, run ao work-queue inspect ITEM to check the saved target and remaining milestone; ao artifact read PATH --session SESSION reads registered reports. Guide unfinished work with ao work-queue message ITEM --request-id ID --message TEXT --delivery steer|queue. Every message subscribes to completion: steer corrects active Chat work; queue waits and supports Terminal leads. Continue the saved commit/push/PR/review workflow; the daemon handles optional Auto merge. Honour Stop/cancel and direct human restrictions. Do not poll, sleep, create replacement leads or just summarize incomplete work as done. AO CLI uses the daemon-issued private transport inside the sandbox. Legacy work_queue_* MCP tools are removed: translate old startup arguments to ao work-queue launch ITEM --attempt ATTEMPT exactly; never recreate dispatched work or change its settings.`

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

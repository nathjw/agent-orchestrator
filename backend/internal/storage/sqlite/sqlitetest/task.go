package sqlitetest

import (
	"context"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/taskworkflow"
)

// ArchiveTask transitions an inert storage fixture through the real workflow.
// It must only be used with fixtures that own no external processes.
func ArchiveTask(ctx context.Context, store *sqlite.Store, id domain.SessionID) error {
	task, found, err := store.GetTaskWorkflow(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("task fixture %s has no workflow", id)
	}
	_, err = taskworkflow.New(store, inertTaskEffects{store}).Run(ctx, taskworkflow.Request{TaskID: id, RequestID: fmt.Sprintf("fixture-archive-%s-%d", id, task.Revision), Command: domain.TaskStopAndArchive, ExpectedRevision: task.Revision})
	return err
}

type inertTaskEffects struct{ store *sqlite.Store }

func (inertTaskEffects) Prepare(context.Context, domain.TaskWorkflow, domain.TaskCommand) (func(), error) {
	return func() {}, nil
}
func (e inertTaskEffects) StopMember(ctx context.Context, _ domain.TaskOperation, member domain.TaskStoppedMember) error {
	rec, _, err := e.store.GetSession(ctx, member.SessionID)
	if err != nil {
		return err
	}
	if rec.Mode == domain.SessionModeChat && rec.Metadata.ControllerGeneration != "" {
		conv, err := e.store.ConversationForSession(ctx, rec.ID)
		if err != nil {
			return err
		}
		if _, err := e.store.CleanupOwnedControllerWork(ctx, rec.ID, conv.ID, rec.Metadata.ControllerGeneration, true, time.Now()); err != nil {
			return err
		}
	}
	_, err = e.store.MutateSessionRecord(ctx, member.SessionID, func(rec *domain.SessionRecord) (bool, error) {
		rec.Activity.State = domain.ActivityExited
		return true, nil
	})
	if err != nil {
		return err
	}
	return e.store.SetTaskAgentStopPending(ctx, member.SessionID, false)
}

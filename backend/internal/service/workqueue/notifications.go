package workqueue

import (
	"context"
	"log/slog"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func startupFailure(i domain.WorkQueueItem) bool {
	return (i.State == "pending" || i.Phase == "blocked") &&
		(strings.HasPrefix(i.Error, "Orchestrator ended without starting this item.") ||
			strings.HasPrefix(i.Error, "Task startup failed: "))
}

// Notify after the failure fact is saved. Reconciliation retries persisted
// failures; the source key keeps delivery idempotent across reads and restarts.
func (s *Service) notifyStartupFailure(ctx context.Context, i domain.WorkQueueItem, reason string) {
	if s.d.Notifications == nil || i.Attempt == "" {
		return
	}
	queue, found, err := s.d.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil || !found || !queue.Running {
		return
	}
	current, found, err := s.d.Store.GetWorkQueueItem(ctx, i.ID)
	if err != nil || !found || current.Attempt != i.Attempt || current.CancelRequested || current.State == "completed" ||
		(current.Phase != "starting" && !startupFailure(current)) {
		return
	}
	label := strings.TrimSpace(i.Title)
	if label == "" {
		label = domain.BoundCoordinationText(strings.Join(strings.Fields(i.Prompt), " "), 120)
	}
	if label == "" {
		label = i.ID
	}
	if err := s.d.Notifications.Notify(ctx, ports.NotificationIntent{
		Type: domain.NotificationWorkQueueStartFailed, ProjectID: i.ProjectID,
		SourceKey:     "work-queue-start:" + i.ID + ":" + i.Attempt,
		WorkItemLabel: label, FailureReason: domain.BoundCoordinationText(reason, 1000),
		CreatedAt: s.d.Now().UTC(),
	}); err != nil {
		slog.WarnContext(ctx, "work queue: startup notification", "item", i.ID, "error", err)
	}
}

// notifyManualIntervention writes only to the human inbox. It never creates an
// agent input or completion callback, including after restart or acknowledgement.
func (s *Service) notifyManualIntervention(ctx context.Context, i domain.WorkQueueItem) {
	if s.d.Notifications == nil || i.Attempt == "" || i.Phase != "blocked" || !strings.HasPrefix(i.Error, manualInterventionPrefix) {
		return
	}
	queue, found, err := s.d.Store.GetWorkQueue(ctx, i.ProjectID)
	if err != nil || !found || !queue.Running {
		return
	}
	current, found, err := s.d.Store.GetWorkQueueItem(ctx, i.ID)
	if err != nil || !found || current.Attempt != i.Attempt || current.Phase != "blocked" || current.Error != i.Error || current.CancelRequested || current.State != "in_progress" {
		return
	}
	label := strings.TrimSpace(i.Title)
	if label == "" {
		label = domain.BoundCoordinationText(strings.Join(strings.Fields(i.Prompt), " "), 120)
	}
	if err := s.d.Notifications.Notify(ctx, ports.NotificationIntent{
		Type: domain.NotificationWorkQueueFailed, ProjectID: i.ProjectID,
		SourceKey:     "work-queue-manual:" + i.ID + ":" + i.Attempt,
		WorkItemLabel: label, FailureReason: domain.BoundCoordinationText(i.Error, 1000),
		CreatedAt: s.d.Now().UTC(),
	}); err != nil {
		slog.WarnContext(ctx, "work queue: manual intervention notification", "item", i.ID, "error", err)
	}
}

package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// EnsureWorkQueue creates a stopped queue and its first lane exactly once.
func (s *Store) EnsureWorkQueue(ctx context.Context, project domain.ProjectID, laneID string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "initialize project work queue", func(q *gen.Queries) error {
		if _, err := q.GetProjectWorkQueue(ctx, string(project)); err == nil {
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := q.InsertProjectWorkQueue(ctx, gen.InsertProjectWorkQueueParams{ProjectID: string(project), CreatedAt: now, UpdatedAt: now}); err != nil {
			return err
		}
		return q.InsertWorkQueueLane(ctx, gen.InsertWorkQueueLaneParams{ID: laneID, ProjectID: string(project), Name: "Lane 1", Position: 1024, MaxConcurrency: int64(domain.DefaultWorkQueueLaneConcurrency), CreatedAt: now})
	})
}

// GetWorkQueue returns durable scheduling intent, never derived agent status.
func (s *Store) GetWorkQueue(ctx context.Context, project domain.ProjectID) (domain.ProjectWorkQueue, bool, error) {
	r, err := s.qr.GetProjectWorkQueue(ctx, string(project))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ProjectWorkQueue{}, false, nil
	}
	return workQueueFromGen(r), err == nil, err
}

// ListScheduledWorkQueues includes stopped queues with unfinished stop work.
func (s *Store) ListScheduledWorkQueues(ctx context.Context, projects ...domain.ProjectID) ([]domain.ProjectWorkQueue, error) {
	ids := "[]"
	if len(projects) != 0 {
		b, err := json.Marshal(projects)
		if err != nil {
			return nil, err
		}
		ids = string(b)
	}
	rows, err := s.preparedReads.ListScheduledWorkQueues(ctx, ids)
	out := make([]domain.ProjectWorkQueue, 0, len(rows))
	for _, r := range rows {
		out = append(out, workQueueFromGen(r))
	}
	return out, err
}

// SetWorkQueueRunning changes intent with an optimistic revision fence.
func (s *Store) SetWorkQueueRunning(ctx context.Context, project domain.ProjectID, revision int64, running bool, rule string, now time.Time) (domain.ProjectWorkQueue, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var out domain.ProjectWorkQueue
	err := s.inTx(ctx, "set queue intent", func(q *gen.Queries) error {
		r, err := q.GetProjectWorkQueue(ctx, string(project))
		if err != nil {
			return err
		}
		if running && r.Revision != revision {
			return domain.ErrWorkQueueConflict
		}
		if !running {
			revision = r.Revision
			rule = r.CompletionRule
		}
		if r.Running == running && r.CompletionRule == rule && r.Error == "" {
			out = workQueueFromGen(r)
			return nil
		}
		if rule != r.CompletionRule {
			active, err := q.ListActiveWorkQueueItems(ctx, string(project))
			if err != nil {
				return err
			}
			if len(active) > 0 {
				return domain.ErrWorkQueueConflict
			}
		}
		n, err := q.UpdateProjectWorkQueue(ctx, gen.UpdateProjectWorkQueueParams{ProjectID: string(project), Revision: revision, Running: running, CompletionRule: rule, UpdatedAt: now})
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrWorkQueueConflict
		}
		r, err = q.GetProjectWorkQueue(ctx, string(project))
		out = workQueueFromGen(r)
		return err
	})
	return out, err
}

// SetWorkQueueError records a changed startup diagnostic without a CDC feedback loop.
func (s *Store) SetWorkQueueError(ctx context.Context, project domain.ProjectID, message string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.SetProjectWorkQueueError(ctx, gen.SetProjectWorkQueueErrorParams{ProjectID: string(project), Error: message, UpdatedAt: now})
}

// ListWorkQueueLanes returns the stable lane order.
func (s *Store) ListWorkQueueLanes(ctx context.Context, project domain.ProjectID) ([]domain.WorkQueueLane, error) {
	rows, err := s.qr.ListWorkQueueLanes(ctx, string(project))
	out := make([]domain.WorkQueueLane, 0, len(rows))
	for _, r := range rows {
		out = append(out, laneFromGen(r))
	}
	return out, err
}

// CreateWorkQueueLane enforces the bounded project lane count transactionally.
func (s *Store) CreateWorkQueueLane(ctx context.Context, lane domain.WorkQueueLane) (domain.WorkQueueLane, error) {
	if err := domain.ValidateWorkQueueLaneName(lane.Name); err != nil {
		return lane, err
	}
	if lane.MaxConcurrency == 0 {
		lane.MaxConcurrency = domain.DefaultWorkQueueLaneConcurrency
	}
	if err := domain.ValidateWorkQueueLaneConcurrency(lane.MaxConcurrency); err != nil {
		return lane, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	err := s.inTx(ctx, "add queue lane", func(q *gen.Queries) error {
		rows, err := q.ListWorkQueueLanes(ctx, string(lane.ProjectID))
		if err != nil {
			return err
		}
		if len(rows) >= 16 {
			return fmt.Errorf("a project can have at most 16 lanes")
		}
		for _, r := range rows {
			if r.Position >= lane.Position {
				lane.Position = r.Position + 1024
			}
		}
		return q.InsertWorkQueueLane(ctx, gen.InsertWorkQueueLaneParams{ID: lane.ID, ProjectID: string(lane.ProjectID), Name: lane.Name, Position: lane.Position, MaxConcurrency: int64(lane.MaxConcurrency), CreatedAt: lane.CreatedAt})
	})
	return lane, err
}

// UpdateWorkQueueLane serializes the comparison with legacy writers and claims.
// Compare instants in Go so SQLite timestamp encodings need not match the wire.
func (s *Store) UpdateWorkQueueLane(ctx context.Context, reviewed domain.WorkQueueLane, next domain.WorkQueueLaneSettings) error {
	if err := next.Validate(); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "update queue lane", func(q *gen.Queries) error {
		// Archiving a project retains its lanes. Check the project under the
		// same lock and transaction as the lane comparison and update.
		project, err := q.GetProject(ctx, reviewed.ProjectID)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrWorkQueueConflict
		}
		if err != nil {
			return err
		}
		if project.ArchivedAt.Valid {
			return domain.ErrWorkQueueProjectArchived
		}
		lanes, err := q.ListWorkQueueLanes(ctx, string(reviewed.ProjectID))
		if err != nil {
			return err
		}
		for _, row := range lanes {
			if row.ID != reviewed.ID {
				continue
			}
			if !row.CreatedAt.Equal(reviewed.CreatedAt) || row.Name != reviewed.Name ||
				int(row.MaxConcurrency) != reviewed.MaxConcurrency || row.Paused != reviewed.Paused {
				return domain.ErrWorkQueueConflict
			}
			n, err := q.UpdateWorkQueueLane(ctx, gen.UpdateWorkQueueLaneParams{
				ProjectID: row.ProjectID, ID: row.ID, Name: next.Name, MaxConcurrency: int64(next.MaxConcurrency), Paused: next.Paused,
			})
			return queueChanged(n, err)
		}
		return domain.ErrWorkQueueConflict
	})
}

// RenameWorkQueueLane changes only its display name.
func (s *Store) RenameWorkQueueLane(ctx context.Context, project domain.ProjectID, id, name string) error {
	if err := domain.ValidateWorkQueueLaneName(name); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.RenameWorkQueueLane(ctx, gen.RenameWorkQueueLaneParams{ID: id, ProjectID: string(project), Name: name})
	return queueChanged(n, err)
}

// SetWorkQueueLanePaused serializes admission intent with item claims.
func (s *Store) SetWorkQueueLanePaused(ctx context.Context, project domain.ProjectID, id string, paused bool) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.SetWorkQueueLanePaused(ctx, gen.SetWorkQueueLanePausedParams{ID: id, ProjectID: string(project), Paused: paused})
	return queueChanged(n, err)
}

// SetWorkQueueLaneConcurrency bounds concurrent active items in one lane.
func (s *Store) SetWorkQueueLaneConcurrency(ctx context.Context, project domain.ProjectID, id string, maxConcurrency int) error {
	if err := domain.ValidateWorkQueueLaneConcurrency(maxConcurrency); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.SetWorkQueueLaneConcurrency(ctx, gen.SetWorkQueueLaneConcurrencyParams{ID: id, ProjectID: string(project), MaxConcurrency: int64(maxConcurrency)})
	return queueChanged(n, err)
}

// DeleteWorkQueueLane retains nonempty lanes and the project's final lane.
func (s *Store) DeleteWorkQueueLane(ctx context.Context, project domain.ProjectID, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.DeleteEmptyWorkQueueLane(ctx, gen.DeleteEmptyWorkQueueLaneParams{ID: id, ProjectID: string(project)})
	return queueChanged(n, err)
}

// CreateWorkQueueItem preserves one immutable create-request identity across retries.
func (s *Store) CreateWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) (domain.WorkQueueItem, error) {
	if caller.HasAutomationScope(ctx) {
		return domain.WorkQueueItem{}, domain.ErrAutomationDraftDenied
	}
	return s.createWorkQueueItem(ctx, item, "", "")
}

func (s *Store) CreateAutomationDraft(ctx context.Context, item domain.WorkQueueItem, host, request string) (domain.WorkQueueItem, error) {
	if !caller.HasAutomationScope(ctx) || host == "" || request == "" {
		return domain.WorkQueueItem{}, domain.ErrAutomationDraftDenied
	}
	g, err := s.AutomationDraftGrant(ctx, host, item.ProjectID, item.LaneID)
	if err != nil {
		return domain.WorkQueueItem{}, err
	}
	item.Settings = g.Settings()
	return s.createWorkQueueItem(ctx, item, host, request)
}

func (s *Store) createWorkQueueItem(ctx context.Context, item domain.WorkQueueItem, host, request string) (domain.WorkQueueItem, error) {
	if item.Category == "" {
		item.Category = "other"
	}
	if err := validateQueueItem(item); err != nil {
		return item, err
	}
	attachments, err := json.Marshal(item.Attachments)
	if err != nil {
		return item, err
	}
	if item.Attachments == nil {
		attachments = []byte("[]")
	}
	var raisedBySession, raisedByName, raisedByRun string
	if item.RaisedByAgent != nil {
		raisedByRun = string(item.RaisedByAgent.RunID)
		raisedBySession, raisedByName = string(item.RaisedByAgent.SessionID), item.RaisedByAgent.Name
	}
	item.Settings.TaskType = item.Settings.TaskType.WithDefault()
	launch, err := s.queueSnapshot(ctx, &item)
	if err != nil {
		return item, err
	}
	data, err := json.Marshal(item.Settings)
	if err != nil {
		return item, err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	err = s.inTx(ctx, "add queue item", func(q *gen.Queries) error {
		if host != "" {
			replay, err := reserveAutomationDraft(ctx, q, host, request, &item)
			if err != nil || replay {
				return err
			}
		}
		old, err := q.GetWorkQueueItem(ctx, item.ID)
		if err == nil {
			if host != "" || old.ProjectID != string(item.ProjectID) || old.CreationHash != item.CreationHash {
				return domain.ErrWorkQueueConflict
			}
			item, err = itemFromGen(old)
			if err != nil {
				return err
			}
			return loadWorkQueueItemRelations(ctx, q, &item)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		// IDs are host-wide. Never restart a deleted item's revision
		// counter, even for a different project or deletion actor. Keep
		// this check inside creation's transaction to fence deletion races.
		retired, err := q.WorkQueueItemIsRetired(ctx, item.ID)
		if err != nil {
			return err
		}
		if retired {
			return domain.ErrWorkQueueItemRetired
		}
		if item.RaisedByAgent != nil && host == "" {
			if !item.Draft || raisedByRun != "" {
				return domain.ErrWorkQueueConflict
			}
			if err := authorizeDraftActor(ctx, q, item.ProjectID, item.RaisedByAgent.SessionID); err != nil {
				return err
			}
		}
		count, err := q.CountPendingWorkQueueItems(ctx, string(item.ProjectID))
		if err != nil {
			return err
		}
		if count >= 1000 {
			return fmt.Errorf("a project can have at most 1,000 unfinished work items")
		}
		if err := editableWorkQueueLane(ctx, q, item.ProjectID, item.LaneID); err != nil {
			return err
		}
		pos, err := q.NextWorkQueueItemPosition(ctx, item.LaneID)
		if err != nil {
			return err
		}
		group, err := queueGroup(ctx, q, item.ProjectID, sql.NullString{}, item.TaskGroupChange)
		if err != nil {
			return err
		}
		if err := saveGraph(ctx, q, launch); err != nil {
			return err
		}
		err = q.InsertWorkQueueItem(ctx, gen.InsertWorkQueueItemParams{TaskGroupID: group, ID: item.ID, ProjectID: string(item.ProjectID), LaneID: item.LaneID, Position: pos, Title: item.Title, Category: item.Category, Draft: item.Draft, Prompt: item.Prompt, SettingsJson: string(data), AttachmentsJson: string(attachments), CreationHash: item.CreationHash, RaisedBySessionID: raisedBySession, RaisedByName: raisedByName, RaisedByRunID: raisedByRun, Parallelisable: item.Parallelisable, CreatedAt: item.CreatedAt, UpdatedAt: item.CreatedAt})
		if err != nil {
			return err
		}
		if err := replaceWorkQueueDependencies(ctx, q, item); err != nil {
			return err
		}
		row, err := q.GetWorkQueueItem(ctx, item.ID)
		if err != nil {
			return err
		}
		receipt := item.DraftReceipt
		item, err = itemFromGen(row)
		item.DraftReceipt = receipt
		if err != nil {
			return err
		}
		return loadWorkQueueItemRelations(ctx, q, &item)
	})
	return item, err
}

// GetWorkQueueItem reads an assignment without admitting work.
func (s *Store) GetWorkQueueItem(ctx context.Context, id string) (domain.WorkQueueItem, bool, error) {
	r, err := s.qr.GetWorkQueueItem(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.WorkQueueItem{}, false, nil
	}
	if err != nil {
		return domain.WorkQueueItem{}, false, err
	}
	item, err := itemFromGen(r)
	if err != nil {
		return item, false, err
	}
	err = loadWorkQueueItemRelations(ctx, s.qr, &item)
	return item, err == nil, err
}

// WorkQueueItemForSession resolves the lead or an additional shared-checkout agent.
// The client-request link also works before the spawn call returns its lead ID.
func (s *Store) WorkQueueItemForSession(ctx context.Context, id domain.SessionID) (domain.WorkQueueItem, bool, error) {
	r, err := s.preparedReads.FindWorkQueueItemForSession(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.WorkQueueItem{}, false, nil
	}
	if err != nil {
		return domain.WorkQueueItem{}, false, err
	}
	item, err := itemFromGen(r)
	if err != nil {
		return item, false, err
	}
	err = loadWorkQueueItemRelations(ctx, s.qr, &item)
	return item, err == nil, err
}

// ListWorkQueueItems returns a bounded project page, active/pending first.
func (s *Store) ListWorkQueueItems(ctx context.Context, project domain.ProjectID) ([]domain.WorkQueueItem, error) {
	rows, err := s.qr.ListProjectWorkQueueItems(ctx, string(project))
	if err != nil {
		return nil, err
	}
	items, err := queueItemsFromGen(rows)
	if err != nil {
		return nil, err
	}
	err = loadWorkQueueRelations(ctx, s.qr, items)
	return items, err
}

// ListActiveAndFailedWorkQueueItems includes startup failures for notification
// recovery and successful auto-merge items with another tracked open PR. Other
// completed history and ordinary pending briefs stay outside scheduler reads.
func (s *Store) ListActiveAndFailedWorkQueueItems(ctx context.Context, project domain.ProjectID) ([]domain.WorkQueueItem, error) {
	rows, err := s.preparedReads.ListActiveAndFailedWorkQueueItems(ctx, string(project))
	if err != nil {
		return nil, err
	}
	return queueItemsFromGen(rows)
}

// ListActiveWorkQueueItems reads only occupied lanes (at most sixteen).
func (s *Store) ListActiveWorkQueueItems(ctx context.Context, project domain.ProjectID) ([]domain.WorkQueueItem, error) {
	rows, err := s.qr.ListActiveWorkQueueItems(ctx, string(project))
	if err != nil {
		return nil, err
	}
	return queueItemsFromGen(rows)
}

// EditWorkQueueItem fences mutable briefs against concurrent claims and edits.
func (s *Store) EditWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) error {
	return s.editWorkQueueItem(ctx, &item, "", false, "")
}

// EditWorkQueueDraft checks eligibility and actor in the same transaction as the write.
func (s *Store) EditWorkQueueDraft(ctx context.Context, item *domain.WorkQueueItem, actor domain.SessionID) error {
	if actor == "" {
		return domain.ErrWorkQueueConflict
	}
	return s.editWorkQueueItem(ctx, item, actor, false, "")
}

// TransitionWorkQueueDraft requires the opposite draft flag at the reviewed revision.
func (s *Store) TransitionWorkQueueDraft(ctx context.Context, item *domain.WorkQueueItem, actor domain.SessionID) error {
	if actor == "" {
		return domain.ErrWorkQueueConflict
	}
	return s.editWorkQueueItem(ctx, item, actor, true, "")
}

func (s *Store) editWorkQueueItem(ctx context.Context, item *domain.WorkQueueItem, actor domain.SessionID, transition bool, host string) error {
	if caller.HasAutomationScope(ctx) != (host != "") {
		return domain.ErrAutomationDraftDenied
	}
	if item.Category == "" {
		item.Category = "other"
	}
	if err := validateQueueItem(*item); err != nil {
		return err
	}
	attachments, err := json.Marshal(item.Attachments)
	if err != nil {
		return err
	}
	if item.Attachments == nil {
		attachments = []byte("[]")
	}
	item.Settings.TaskType = item.Settings.TaskType.WithDefault()
	// Withdrawal must work even when a saved reader or publisher is offline.
	var launch domain.WorkflowLaunch
	if !transition || !item.Draft {
		launch, err = s.queueSnapshot(ctx, item)
		if err != nil {
			return err
		}
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "edit pending queue item", func(q *gen.Queries) error {
		var grant *domain.AutomationDraftGrant
		if host != "" {
			receipt, g, err := activePendingReceipt(ctx, q, host, item.ProjectID, item.ID)
			if err != nil {
				return err
			}
			item.DraftReceipt = &receipt
			if receipt.MarkedPendingAt != nil {
				return nil
			}
			grant = g
		}
		old, err := q.GetWorkQueueItem(ctx, item.ID)
		if actor != "" && errors.Is(err, sql.ErrNoRows) {
			return domain.ErrWorkQueueConflict
		}
		if err != nil {
			return err
		}
		// A pre-cutover approval has no trusted binding. An agent must not
		// clear its admission error by cycling through draft and pending.
		var admissionError string
		if old.Error == approvalRequired {
			if actor != "" || !item.Draft && item.Settings.WorkflowRef == "" {
				return fmt.Errorf("%w: %s", domain.ErrWorkQueueWorkflow, approvalRequired)
			}
			if item.Draft {
				admissionError = approvalRequired
			}
		}
		if actor != "" {
			if old.State != "pending" || old.StartedAt.Valid || old.LeadSessionID != "" || old.ProjectID != string(item.ProjectID) || old.Revision != item.Revision {
				return domain.ErrWorkQueueConflict
			}
			if transition {
				if old.Draft == item.Draft {
					return domain.ErrWorkQueueConflict
				}
			} else if !old.Draft || !item.Draft {
				return domain.ErrWorkQueueConflict
			}
			if grant != nil {
				if err := checkAutomationDraft(ctx, q, old, item, grant); err != nil {
					return err
				}
			} else if err := authorizeDraftActor(ctx, q, item.ProjectID, actor); err != nil {
				return err
			}
		}
		if transition {
			var saved domain.WorkQueueSettings
			if err := json.Unmarshal([]byte(old.SettingsJson), &saved); err != nil {
				return err
			}
			// The immutable graph digest covers every resolved reader's account,
			// model and effort. Never rebind a reviewed revision on promotion.
			if !item.Draft && saved.WorkflowRef == "" && saved.TaskType.WithDefault() == domain.TaskImplementation {
				effective, err := (workflow.Selection{Task: saved.TaskType}).ForRoot(domain.KindWorker, "")
				if err != nil || effective.Ref != item.Settings.WorkflowRef {
					return fmt.Errorf("%w: %w", domain.ErrWorkQueueWorkflow, domain.ErrTaskChanged)
				}
				saved.WorkflowRef, saved.WorkflowSnapshot = effective.Ref, launch.Snapshot
			}
			if !item.Draft && saved.WorkflowSnapshot != launch.Snapshot {
				return fmt.Errorf("%w: %w", domain.ErrWorkQueueWorkflow, domain.ErrTaskChanged)
			}
			if item.Draft && saved.WorkflowPublisher != nil {
				// Publisher consent is embedded in the graph as well as the settings.
				saved.WorkflowPublisher = nil
				saved.WorkflowSnapshot = ""
			}
			saved.TaskType = saved.TaskType.WithDefault()
			item.Settings = saved
		}
		if grant != nil {
			n, err := q.PromoteAutomationDraft(ctx, gen.PromoteAutomationDraftParams{ID: item.ID, ProjectID: string(item.ProjectID), LaneID: item.LaneID, UpdatedAt: item.UpdatedAt})
			if err := queueChanged(n, err); err != nil {
				return err
			}
			item.DraftReceipt.MarkedPendingAt = &item.UpdatedAt
			return recordDraftEdit(ctx, q, item, actor)
		}
		data, err := json.Marshal(item.Settings)
		if err != nil {
			return err
		}
		if err := editableWorkQueueLane(ctx, q, item.ProjectID, item.LaneID); err != nil {
			return err
		}
		if old.LaneID != item.LaneID {
			item.Position, err = q.NextWorkQueueItemPosition(ctx, item.LaneID)
			if err != nil {
				return err
			}
		} else {
			item.Position = old.Position
		}
		group, err := queueGroup(ctx, q, item.ProjectID, old.TaskGroupID, item.TaskGroupChange)
		if err != nil {
			return err
		}
		if err := saveGraph(ctx, q, launch); err != nil {
			return err
		}
		n, err := q.EditPendingWorkQueueItem(ctx, gen.EditPendingWorkQueueItemParams{Error: admissionError, TaskGroupID: group, ID: item.ID, ProjectID: string(item.ProjectID), Revision: item.Revision, LaneID: item.LaneID, Position: item.Position, Title: item.Title, Category: item.Category, Draft: item.Draft, Prompt: item.Prompt, SettingsJson: string(data), AttachmentsJson: string(attachments), Parallelisable: item.Parallelisable, UpdatedAt: item.UpdatedAt})
		if err := queueChanged(n, err); err != nil {
			return err
		}
		if !transition {
			if err := replaceWorkQueueDependencies(ctx, q, *item); err != nil {
				return err
			}
		}
		if actor != "" {
			item.Error, item.RuntimeFailures = "", 0
			// Return both directions of the graph at the saved revision.
			if err := loadWorkQueueItemRelations(ctx, q, item); err != nil {
				return err
			}
			return recordDraftEdit(ctx, q, item, actor)
		}
		return nil
	})
}

func recordDraftEdit(ctx context.Context, q *gen.Queries, item *domain.WorkQueueItem, actor domain.SessionID) error {
	return q.RecordWorkQueueDraftMutation(ctx, gen.RecordWorkQueueDraftMutationParams{ItemID: item.ID, ProjectID: string(item.ProjectID), Revision: item.Revision, Action: "edit", ActorSessionID: string(actor), CreatedAt: item.UpdatedAt})
}

func authorizeDraftActor(ctx context.Context, q *gen.Queries, project domain.ProjectID, actor domain.SessionID) error {
	allowed, err := q.AgentCanManageWorkQueueDraft(ctx, gen.AgentCanManageWorkQueueDraftParams{Actor: actor, ProjectID: &project})
	if err != nil {
		return err
	}
	if !allowed {
		return domain.ErrWorkQueueConflict
	}
	return nil
}

// DeleteWorkQueueDraft never removes admitted work, even with a current revision.
func (s *Store) DeleteWorkQueueDraft(ctx context.Context, project domain.ProjectID, id string, revision int64, actor domain.SessionID, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "delete agent draft", func(q *gen.Queries) error {
		old, err := q.GetWorkQueueItem(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrWorkQueueConflict
		}
		if err != nil {
			return err
		}
		if !old.Draft || old.State != "pending" || old.StartedAt.Valid || old.LeadSessionID != "" || old.ProjectID != string(project) || old.Revision != revision {
			return domain.ErrWorkQueueConflict
		}
		if err := authorizeDraftActor(ctx, q, project, actor); err != nil {
			return err
		}
		if err := deletePendingWorkQueueItem(ctx, q, gen.DeletePendingWorkQueueItemParams{ID: id, ProjectID: string(project), Revision: revision}); err != nil {
			return err
		}
		return q.RecordWorkQueueDraftMutation(ctx, gen.RecordWorkQueueDraftMutationParams{ItemID: id, ProjectID: string(project), Revision: revision, Action: "delete", ActorSessionID: string(actor), CreatedAt: now})
	})
}

// DeleteWorkQueueItem can never delete an admitted or completed assignment.
func (s *Store) DeleteWorkQueueItem(ctx context.Context, project domain.ProjectID, id string, revision int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "delete pending queue item", func(q *gen.Queries) error {
		return deletePendingWorkQueueItem(ctx, q, gen.DeletePendingWorkQueueItemParams{ID: id, ProjectID: string(project), Revision: revision})
	})
}

// ClaimWorkQueueItem atomically reserves a lane and the project's startup slot.
func (s *Store) ClaimWorkQueueItem(ctx context.Context, project domain.ProjectID, attempt, dispatchID string, now time.Time) (domain.WorkQueueItem, bool, error) {
	candidates, err := s.preparedReads.ListWorkQueueStartCandidate(ctx, gen.ListWorkQueueStartCandidateParams{
		ProjectID: string(project), PRReviewEnabled: domain.TaskPRReview.Available(),
	})
	if err != nil || len(candidates) == 0 {
		return domain.WorkQueueItem{}, false, err
	}
	candidate, found, err := s.GetWorkQueueItem(ctx, candidates[0])
	if err != nil || !found || candidate.ProjectID != project {
		return domain.WorkQueueItem{}, false, err
	}
	check := s.CheckWorkflowStart(ctx, candidate)
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if check != nil {
		if ctx.Err() != nil {
			return domain.WorkQueueItem{}, false, ctx.Err()
		}
		_, err = s.qw.RejectWorkflowStart(ctx, gen.RejectWorkflowStartParams{ID: candidate.ID, Revision: candidate.Revision, ProjectID: string(project), PRReviewEnabled: domain.TaskPRReview.Available(), Now: now, Error: "Workflow unavailable. Check settings and save again. " + check.Error()})
		return domain.WorkQueueItem{}, false, err
	}
	r, err := s.qw.ClaimNextWorkQueueItem(ctx, gen.ClaimNextWorkQueueItemParams{
		CheckedID: candidate.ID, CheckedRevision: candidate.Revision,
		ProjectID: string(project), Attempt: attempt, DispatchID: dispatchID,
		Now:             sql.NullTime{Time: now, Valid: true},
		PRReviewEnabled: domain.TaskPRReview.Available(),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.WorkQueueItem{}, false, nil
	}
	if err != nil {
		return domain.WorkQueueItem{}, false, err
	}
	item, err := itemFromGen(r)
	return item, err == nil, err
}

// UpdateWorkQueueItem changes workflow facts with a revision fence; late writers
// cannot reset a completed/cancelled assignment or rewrite its saved brief.
func (s *Store) UpdateWorkQueueItem(ctx context.Context, item domain.WorkQueueItem) error {
	return s.updateWorkQueueItem(ctx, item, "", nil)
}

// DeliverWorkflowOffer commits a revalidated queue decision and its receipt
// together. The queue owns selection of the current proof.
func (s *Store) DeliverWorkflowOffer(ctx context.Context, item domain.WorkQueueItem, key string) error {
	if key == "" || item.State != "completed" || item.Outcome != "completed" || item.CancelRequested {
		return domain.ErrWorkQueueConflict
	}
	return s.updateWorkQueueItem(ctx, item, key, nil)
}

// DeliverLiveOffer fences the evidence read with the change log. An
// intervening commit forces another observation, even for a same-head edit.
func (s *Store) DeliverLiveOffer(ctx context.Context, item domain.WorkQueueItem, key string, sequence int64) error {
	if key == "" || item.State != "completed" || item.Outcome != "completed" || item.CancelRequested {
		return domain.ErrWorkQueueConflict
	}
	return s.updateWorkQueueItem(ctx, item, key, &sequence)
}

func (s *Store) updateWorkQueueItem(ctx context.Context, item domain.WorkQueueItem, key string, sequence *int64) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	params := gen.UpdateWorkQueueItemWorkflowParams{ID: item.ID, Revision: item.Revision, State: item.State, Phase: item.Phase, Outcome: item.Outcome, Error: item.Error, LeadSessionID: string(item.LeadSessionID), OrchestratorID: string(item.OrchestratorID), Attempt: item.Attempt, DispatchID: item.DispatchID, DispatchAccepted: item.DispatchAccepted, CancelRequested: item.CancelRequested, ResumeGeneration: item.ResumeGeneration, RuntimeFailures: item.RuntimeFailures, UpdatedAt: item.UpdatedAt, StartedAt: queueNullTime(item.StartedAt), CompletedAt: queueNullTime(item.CompletedAt)}
	if item.State != "completed" {
		n, err := s.qw.UpdateWorkQueueItemWorkflow(ctx, params)
		return queueChanged(n, err)
	}
	return s.inTx(ctx, "update queue workflow", func(q *gen.Queries) error {
		if item.Outcome == "completed" {
			owned, err := q.QueueWorkflowOwned(ctx, item.ID)
			if err != nil {
				return err
			}
			if owned || key != "" {
				current, err := q.GetWorkQueueItem(ctx, item.ID)
				if err != nil {
					return err
				}
				if key == "" || current.LeadSessionID != string(item.LeadSessionID) || current.PRCycle != item.PRCycle {
					return domain.ErrWorkQueueConflict
				}
				if current.SettingsJson != "" {
					saved, err := itemFromGen(current)
					if err != nil {
						return err
					}
					if saved.Settings.WorkflowRef != "" {
						latest, err := q.MaxChangeLogSeq(ctx)
						if err != nil {
							return err
						}
						if sequence == nil || latest != *sequence {
							return domain.ErrWorkQueueConflict
						}
					}
				}
				n, err := q.ConsumeWorkflowOffer(ctx, gen.ConsumeWorkflowOfferParams{Item: item.ID, SignalKey: key, Receipt: fmt.Sprintf("%s/%d/%d", item.ID, item.PRCycle, item.Revision)})
				if err := queueChanged(n, err); err != nil {
					return err
				}
			}
			held, err := q.QueueBudgetBlocked(ctx, item.ID)
			if err != nil {
				return err
			}
			if held {
				return domain.ErrWorkQueueConflict
			}
		}
		if item.Outcome == "completed" && item.LeadSessionID != "" {
			rec, err := q.GetSession(ctx, item.LeadSessionID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				workflow, err := q.GetTaskWorkflow(ctx, item.LeadSessionID)
				if err != nil {
					return err
				}
				if workflow.Lifecycle == string(domain.TaskOnHold) {
					return domain.ErrWorkQueueConflict
				}
				if _, err := q.GetActiveTaskOperation(ctx, workflow.TaskID); err == nil {
					return domain.ErrWorkQueueConflict
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
			}
			if err == nil && rec.TaskType == string(domain.TaskPRReview) {
				if err := validateReviewAssignment(ctx, q, item.LeadSessionID); err != nil {
					return err
				}
			}
		}
		n, err := q.UpdateWorkQueueItemWorkflow(ctx, params)
		if err := queueChanged(n, err); err != nil {
			return err
		}
		// These captures belong to the delivery just closed. A later
		// follow-up must acquire its own execution ownership.
		return q.ClearWorkQueuePause(ctx, item.ID)
	})
}

// ReopenWorkQueueItemForPR admits a successful item's next tracked PR cycle.
// The write checks current queue intent and lane ownership atomically; ordinary
// workflow updates still cannot reopen completed or cancelled assignments.
func (s *Store) ReopenWorkQueueItemForPR(ctx context.Context, item domain.WorkQueueItem, generation int64, now time.Time) (bool, error) {
	if !item.Settings.TaskType.Eligibility().AutoMerge {
		return false, nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var reopened bool
	err := s.inTx(ctx, "reopen completed queue item", func(q *gen.Queries) error {
		lane, err := q.WorkQueueFollowupLane(ctx, item.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		n, err := q.ReopenWorkQueueItemForPR(ctx, gen.ReopenWorkQueueItemForPRParams{ID: item.ID, LaneID: lane, Revision: item.Revision, Generation: generation, Now: now})
		reopened = n == 1
		return err
	})
	return reopened, err
}

// MoveWorkQueueItem atomically moves one pending item and rebuilds its target
// lane's pending order. Concurrent claim/edit invalidates the whole operation.
func (s *Store) MoveWorkQueueItem(ctx context.Context, project domain.ProjectID, id, laneID, beforeID, afterID string, revision int64, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "move queue item", func(q *gen.Queries) error {
		item, err := q.GetWorkQueueItem(ctx, id)
		if err != nil {
			return err
		}
		if item.ProjectID != string(project) || item.State != "pending" || item.Revision != revision {
			return domain.ErrWorkQueueConflict
		}
		lanes, err := q.ListWorkQueueLanes(ctx, string(project))
		if err != nil {
			return err
		}
		valid := false
		for _, l := range lanes {
			valid = valid || l.ID == laneID
		}
		if !valid {
			return domain.ErrWorkQueueConflict
		}
		rows, err := q.ListPendingWorkQueueLaneItems(ctx, laneID)
		if err != nil {
			return err
		}
		ordered := make([]gen.WorkQueueItem, 0, len(rows)+1)
		inserted := false
		for _, r := range rows {
			if r.ID == id {
				continue
			}
			if r.ID == beforeID {
				ordered = append(ordered, item)
				inserted = true
			}
			ordered = append(ordered, r)
		}
		if !inserted {
			if beforeID != "" && beforeID != id {
				return domain.ErrWorkQueueConflict
			}
			ordered = append(ordered, item)
		}
		for i, r := range ordered {
			// Move down passes one neighbour. Admission or removal of that
			// neighbour need not advance the moving item's revision.
			if r.ID == id && afterID != "" && (i == 0 || ordered[i-1].ID != afterID) {
				return domain.ErrWorkQueueConflict
			}
			n, err := q.SetPendingWorkQueueItemPosition(ctx, gen.SetPendingWorkQueueItemPositionParams{ID: r.ID, Revision: r.Revision, LaneID: laneID, Position: int64(i+1) * 1024, UpdatedAt: now})
			if err := queueChanged(n, err); err != nil {
				return err
			}
		}
		return nil
	})
}
func queueChanged(n int64, err error) error {
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrWorkQueueConflict
	}
	return nil
}
func validateQueueItem(item domain.WorkQueueItem) error {
	if err := domain.ValidateWorkQueueCategory(item.Category); err != nil {
		return err
	}
	if err := domain.ValidateWorkQueueTitle(item.Title); err != nil {
		return err
	}
	if err := item.Settings.ValidatePrompt(item.Prompt, item.Draft); err != nil {
		return err
	}
	if err := item.Settings.Validate(); err != nil {
		return err
	}
	item.Settings.TaskType = item.Settings.TaskType.WithDefault()
	data, err := json.Marshal(item.Settings)
	if err != nil {
		return err
	}
	if len(data) > 65536 {
		return fmt.Errorf("agent settings exceed 64 KiB")
	}
	return nil
}
func queueNullTime(t *time.Time) sql.NullTime {
	if t == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *t, Valid: true}
}
func queueTime(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}
func workQueueFromGen(r gen.ProjectWorkQueue) domain.ProjectWorkQueue {
	return domain.ProjectWorkQueue{ProjectID: domain.ProjectID(r.ProjectID), Running: r.Running, Generation: r.Generation, Revision: r.Revision, CompletionRule: r.CompletionRule, Error: r.Error, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}
func laneFromGen(r gen.WorkQueueLane) domain.WorkQueueLane {
	return domain.WorkQueueLane{ID: r.ID, ProjectID: domain.ProjectID(r.ProjectID), Name: r.Name, Paused: r.Paused, MaxConcurrency: int(r.MaxConcurrency), Position: r.Position, CreatedAt: r.CreatedAt}
}
func itemFromGen(r gen.WorkQueueItem) (domain.WorkQueueItem, error) {
	var settings domain.WorkQueueSettings
	if err := json.Unmarshal([]byte(r.SettingsJson), &settings); err != nil {
		return domain.WorkQueueItem{}, fmt.Errorf("decode queue item settings: %w", err)
	}
	var attachments []domain.WorkQueueAttachment
	if err := json.Unmarshal([]byte(r.AttachmentsJson), &attachments); err != nil {
		return domain.WorkQueueItem{}, fmt.Errorf("decode queue attachments: %w", err)
	}
	var raisedBy *domain.WorkQueueAgent
	if r.RaisedBySessionID != "" {
		raisedBy = &domain.WorkQueueAgent{RunID: domain.AutomationRunID(r.RaisedByRunID), SessionID: domain.SessionID(r.RaisedBySessionID), Name: r.RaisedByName}
	}
	settings.TaskType = settings.TaskType.WithDefault()
	return domain.WorkQueueItem{ObsoleteAgents: r.ObsoleteAgents, TaskGroupID: r.TaskGroupID.String, RootHoldOperationID: r.RootHoldOperationID, LastTaskHoldAt: queueTime(r.LastTaskHoldAt), RaisedByAgent: raisedBy, Attachments: attachments, ID: r.ID, CreationHash: r.CreationHash, ProjectID: domain.ProjectID(r.ProjectID), LaneID: r.LaneID, Position: r.Position, Title: r.Title, Parallelisable: r.Parallelisable, Category: r.Category, Draft: r.Draft, Prompt: r.Prompt, Settings: settings, State: r.State, Phase: r.Phase, Outcome: r.Outcome, Error: r.Error, LeadSessionID: domain.SessionID(r.LeadSessionID), OrchestratorID: domain.SessionID(r.OrchestratorID), Attempt: r.Attempt, DispatchID: r.DispatchID, DispatchAccepted: r.DispatchAccepted, CancelRequested: r.CancelRequested, PRCycle: r.PRCycle, FollowupFailureRevision: r.FollowupFailureRevision, ResumeGeneration: r.ResumeGeneration, RuntimeFailures: r.RuntimeFailures, Revision: r.Revision, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, StartedAt: queueTime(r.StartedAt), CompletedAt: queueTime(r.CompletedAt)}, nil
}
func queueItemsFromGen(rows []gen.WorkQueueItem) ([]domain.WorkQueueItem, error) {
	out := make([]domain.WorkQueueItem, 0, len(rows))
	for _, r := range rows {
		item, err := itemFromGen(r)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// ListWorkQueueFollowupOwners reads execution ownership without occupying lanes.
func (s *Store) ListWorkQueueFollowupOwners(ctx context.Context, project domain.ProjectID) ([]domain.WorkQueueItem, error) {
	rows, err := s.preparedReads.ListWorkQueueFollowupOwners(ctx, string(project))
	if err != nil {
		return nil, err
	}
	return queueItemsFromGen(rows)
}

// CancelCompletedWorkQueueFollowup retains the successful delivery history.
func (s *Store) CancelCompletedWorkQueueFollowup(ctx context.Context, item domain.WorkQueueItem, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.CancelCompletedWorkQueueFollowup(ctx, gen.CancelCompletedWorkQueueFollowupParams{ID: item.ID, Revision: item.Revision, Now: now})
	return queueChanged(n, err)
}

// SetWorkQueueFollowupError changes only the current lead's lifecycle diagnostic,
// preserving the completed delivery, outcome and timestamp. Stale writes wait for
// fresh reconciliation; unchanged messages do not emit duplicate change events.
func (s *Store) SetWorkQueueFollowupError(ctx context.Context, item domain.WorkQueueItem, message string, now time.Time) (bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.SetWorkQueueFollowupError(ctx, gen.SetWorkQueueFollowupErrorParams{ID: item.ID, Revision: item.Revision, LeadSessionID: string(item.LeadSessionID), Error: message, RuntimeFailures: item.RuntimeFailures, Now: now})
	return n > 0, err
}

// editableWorkQueueLane excludes the system-owned completed lane from writes.
func editableWorkQueueLane(ctx context.Context, q *gen.Queries, project domain.ProjectID, id string) error {
	lanes, err := q.ListWorkQueueLanes(ctx, string(project))
	if err != nil {
		return err
	}
	for _, lane := range lanes {
		if lane.ID == id {
			return nil
		}
	}
	return domain.ErrWorkQueueConflict
}

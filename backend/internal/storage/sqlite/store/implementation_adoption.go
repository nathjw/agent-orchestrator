package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	flow "github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

type AdoptionState string

const (
	AdoptionPreserve AdoptionState = "preserve"
	AdoptionHistory  AdoptionState = "history"
	AdoptionReady    AdoptionState = "ready"
	AdoptionReview   AdoptionState = "review"
	AdoptionBlocked  AdoptionState = "blocked"
)

const approvalRequired = "Implementation workflow approval required. Review the settings and save this item before starting."

// ImplementationCandidate contains no provider payloads or prompts. The private
// comparison token is local to one inventory, never a client capability.
type ImplementationCandidate struct {
	Root                                 domain.SessionID
	Project                              domain.ProjectID
	Item, Ref, Run                       string
	Epoch, Revision, Cycle, ItemRevision int64
	Held                                 bool
	State                                AdoptionState
	Reason                               string
	token                                string
	shutdownGeneration                   int64
}

func (c *ImplementationCandidate) block(reason string) {
	c.State, c.Reason = AdoptionBlocked, reason
}

// ImplementationInventory takes one read snapshot, including standalone tasks
// and items without leads. It never resolves accounts or starts a receiver.
func (s *Store) ImplementationInventory(ctx context.Context) ([]ImplementationCandidate, error) {
	var out []ImplementationCandidate
	err := s.WorkflowRead(ctx, func(q *gen.Queries) error {
		roots, err := q.ImplementationRoots(ctx)
		if err != nil {
			return err
		}
		for _, id := range roots {
			c, _, err := implementationCandidate(ctx, q, id)
			if err != nil {
				return err
			}
			out = append(out, c)
		}
		items, err := q.ImplementationUnboundItems(ctx)
		if err != nil {
			return err
		}
		for _, id := range items {
			row, err := q.GetWorkQueueItem(ctx, id)
			if err != nil {
				return err
			}
			c := ImplementationCandidate{Project: domain.ProjectID(row.ProjectID), Item: id, ItemRevision: row.Revision, State: AdoptionPreserve}
			i, err := itemFromGen(row)
			switch {
			case err != nil || row.ObsoleteAgents:
				c.block("Inspect the unsupported queue settings before admission.")
			case row.State != "pending" || row.StartedAt.Valid || row.DispatchID != "" || row.CancelRequested:
				c.block("Reconcile the original queue assignment and cancellation before binding its lead.")
			case row.Draft:
				c.Reason = "Draft awaiting approval."
			case i.Settings.WorkflowRef != "":
				c.Ref = i.Settings.WorkflowRef
				raw, err := q.WorkflowGraph(ctx, i.Settings.WorkflowSnapshot)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				if plan, err := flow.PinnedImplementation(raw, i.Settings.WorkflowSnapshot, c.Ref, true, i.Settings.AutoMerge); err != nil || plan.Planning() {
					c.block("Check the approved snapshot and delivery contract. Review and save the item again.")
				}
			case row.Error != "":
				c.block(approvalRequired)
			default:
				c.State, c.Reason = AdoptionReview, approvalRequired
			}
			out = append(out, c)
		}
		return nil
	})
	return out, err
}

func implementationCandidate(ctx context.Context, q *gen.Queries, id domain.SessionID) (ImplementationCandidate, domain.SessionRecord, error) {
	c := ImplementationCandidate{Root: id, State: AdoptionPreserve}
	row, err := q.GetSession(ctx, id)
	if err != nil {
		return c, domain.SessionRecord{}, err
	}
	rec := rowToRecord(row)
	if rec.Kind != domain.KindWorker || rec.TaskParentID != "" || rec.TaskType.WithDefault() != domain.TaskImplementation {
		return c, rec, domain.ErrTaskTypeIneligible
	}
	c.Project = rec.ProjectID
	task, err := q.GetTaskWorkflow(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		c.block("Restore the missing task lifecycle before changing ownership.")
		return c, rec, nil
	}
	if err != nil {
		return c, rec, err
	}
	c.Epoch, c.Revision, c.Held = task.Epoch, task.Revision, task.Lifecycle == string(domain.TaskOnHold)
	owner, err := q.WorkflowOwner(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		c.block("Inspect the missing workflow owner before proceeding.")
		return c, rec, nil
	}
	if err != nil {
		return c, rec, err
	}
	c.Ref, c.Run, c.Item = owner.WorkflowRef, owner.RunID, owner.Item
	item, err := q.FindWorkQueueItemForSession(ctx, id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, rec, err
	}
	if item.ID != "" {
		c.Item, c.ItemRevision, c.Cycle = item.ID, item.Revision, item.PRCycle
	}
	if owner.Executor == "engine" {
		raw, err := q.WorkflowGraph(ctx, owner.Snapshot)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return c, rec, err
		}
		plan, invalid := flow.PinnedImplementation(raw, owner.Snapshot, owner.WorkflowRef, false, false)
		if owner.Problem != "" || owner.ObsoleteAgents || invalid != nil || plan.Planning() || owner.Item != item.ID {
			c.block("Inspect the existing workflow and outstanding receipts. Keep its pinned owner.")
		}
		return c, rec, nil
	}
	if owner != (gen.WorkflowOwner{Root: string(id), Executor: "legacy"}) {
		c.block("Inspect the existing execution and its receipts before changing ownership.")
		return c, rec, nil
	}
	if task.Lifecycle == string(domain.TaskArchived) || task.Lifecycle == string(domain.TaskCompleted) || rec.IsTerminated {
		// Completion can precede the last queue callback and lane release.
		if item.State == "in_progress" {
			c.block("Reconcile the original queue callback and finish delivery before retiring this lane.")
			return c, rec, nil
		}
		c.State = AdoptionHistory
		return c, rec, nil
	}
	if _, err = q.GetActiveTaskOperation(ctx, string(id)); err == nil {
		c.block("Finish or recover the active task operation before retrying.")
		return c, rec, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return c, rec, err
	}
	if rec.ProjectID != "" {
		project, err := q.GetProject(ctx, rec.ProjectID)
		if errors.Is(err, sql.ErrNoRows) {
			c.block("Restore the missing project before changing ownership.")
			return c, rec, nil
		}
		if err != nil {
			return c, rec, err
		}
		if project.ArchivedAt.Valid {
			c.State = AdoptionHistory
			return c, rec, nil
		}
	}
	busy, err := q.TaskMembersBusyForWorkflowChange(ctx, id)
	if err != nil {
		return c, rec, err
	}
	if row.IsTaskPreparation || busy || row.TaskCostLimitReached != 0 || rec.TaskAgentArchived || rec.ProvisionState.WithDefault() != domain.SessionProvisionReady ||
		!c.Held && (task.Lifecycle != string(domain.TaskOpen) || rec.Activity.State != domain.ActivityIdle) {
		c.block("Wait for idle members or explicitly resume stopped, locked or budget-held work.")
		return c, rec, nil
	}
	unsettled, err := taskHasUnsettledWork(ctx, q, id)
	if err != nil && !errors.Is(err, domain.ErrTaskUnsettled) {
		return c, rec, err
	}
	work, err := q.ListTaskAutoMergeWork(ctx, id)
	if err != nil {
		return c, rec, err
	}
	if unsettled || len(work) > 0 || rec.Metadata.ConversationCheckpointUnsettled {
		c.block("Settle active turns, queued input, reviews, pauses and notifications before retrying.")
		return c, rec, nil
	}
	stopped, err := WorkflowLeadHeld(ctx, q, id)
	if err != nil {
		return c, rec, err
	}
	// A pre-cutover shutdown captured even idle queue controllers. Only a
	// quiescent capture for the current running intent can be consumed,
	// together with the ownership write. All other pauses remain fences.
	var capture string
	if item.Phase == "paused" && !c.Held {
		capture, err = q.ImplementationShutdownPause(ctx, item.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return c, rec, err
		}
		var pause domain.WorkQueuePause
		if err == nil && json.Unmarshal([]byte(capture), &pause) == nil && !pause.CapturedAt.IsZero() &&
			!pause.Cancelled && !pause.Stopped && !pause.Reviewer && len(pause.Active) == 0 && slices.Contains(pause.Agents, id) {
			c.shutdownGeneration = pause.Generation
		}
	}
	outstanding, err := q.ImplementationOutstanding(ctx, gen.ImplementationOutstandingParams{Root: string(id), Item: c.Item, ShutdownGeneration: c.shutdownGeneration})
	if err != nil {
		return c, rec, err
	}
	if stopped || outstanding || row.ClientRequestID != "" && !row.ClientRequestCommitted || row.AutomationRunID != nil && !row.AutomationLaunchCompleted {
		c.block("Inspect the original input, stop and queue receipts. Recover the same request before retrying.")
		return c, rec, nil
	}
	merge, err := q.GetTaskAutoMerge(ctx, string(id))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, rec, err
	}
	key, coordinated := domain.CoordinationWorkID(row.ClientRequestID)
	if strings.HasPrefix(row.ClientRequestID, "work:") && !coordinated ||
		coordinated && strings.HasPrefix(key, domain.WorkQueueLeadRequestID("")) && c.Item == "" {
		c.block("Reconcile the original assignment and its queue binding before changing ownership.")
		return c, rec, nil
	}
	if coordinated {
		w, err := q.GetCoordinationWork(ctx, key)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return c, rec, err
		}
		if w.Operation != "spawn" || w.TargetSessionID != string(id) || row.ClientRequestHash != w.RequestHash ||
			!w.AcceptedAt.Valid || w.Phase != "finished" || !domain.ValidCoordinationOutcome(w.Outcome) || w.Outcome == "delivery_unknown" ||
			c.Item != "" && w.CallerSessionID != item.OrchestratorID ||
			c.shutdownGeneration > 0 && w.Outcome != "completed" {
			c.block("Verify the lead receipt. Recover only the original assignment if proven unsent.")
			return c, rec, nil
		}
	}
	automatic := merge.Enabled
	if c.Item != "" {
		i, err := itemFromGen(item)
		active := i.State == "in_progress" && (i.Phase == "running" || c.shutdownGeneration > 0)
		released := i.State == "completed" && i.Outcome == "completed"
		if err != nil || i.ObsoleteAgents || i.Draft || i.CancelRequested || i.LeadSessionID != id || i.ProjectID != rec.ProjectID ||
			i.Settings.TaskType.WithDefault() != domain.TaskImplementation || i.Settings.WorkflowRef != "" || i.Settings.WorkflowSnapshot != "" ||
			!active && !released {
			c.block("Check the original queue binding, lane, cancellation and delivery cycle.")
			return c, rec, nil
		}
		if !coordinated || key != domain.WorkQueueLeadRequestID(c.Item) || !item.DispatchAccepted {
			c.block("Verify the queue lead receipt. Recover only the original assignment if proven unsent.")
			return c, rec, nil
		}
		automatic = i.Settings.AutoMerge
	}
	prs, err := q.ListPRsBySession(ctx, id)
	if err != nil {
		return c, rec, err
	}
	for _, pr := range prs {
		if pr.IsMerged != 0 || pr.IsClosed != 0 {
			continue
		}
		var receipt struct {
			Feedback domain.ReviewFeedbackDeliveryState
		}
		if pr.HeadSha == "" || pr.LastNudgeSignature != "" && json.Unmarshal([]byte(pr.LastNudgeSignature), &receipt) != nil || len(receipt.Feedback.Pending) > 0 || len(receipt.Feedback.Blocked) > 0 {
			c.block("Refresh the PR head and reconcile outstanding feedback delivery before retrying.")
			return c, rec, nil
		}
		// The old selector had no exact per-write receipt. A green cached PR
		// cannot establish non-submission after an interrupted merge.
		if automatic {
			c.block("Check the original merge with the provider. Refresh settlement or revoke Auto Merge before retrying.")
			return c, rec, nil
		}
	}
	reviews, err := q.ListReviewRunsBySession(ctx, id)
	if err != nil {
		return c, rec, err
	}
	roster, err := q.GetTaskReviewerSettings(ctx, string(id))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return c, rec, err
	}
	c.token = flow.Identity(row.Revision, task, merge, item, prs, reviews, roster, capture)
	c.State = AdoptionReady
	return c, rec, nil
}

// AdoptImplementation is a single bounded pass for a quiesced host. The
// caller must keep old admissions stopped, including for blocked candidates.
// Recovery is a new inventory after settling the reported obligation.
func (s *Store) AdoptImplementation(ctx context.Context, candidate ImplementationCandidate) error {
	if candidate.State == AdoptionReview && candidate.Root == "" {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		row, err := s.qw.GetWorkQueueItem(ctx, candidate.Item)
		if err != nil {
			return err
		}
		if row.Error == approvalRequired {
			return nil
		}
		i, err := itemFromGen(row)
		if err != nil || i.Settings.TaskType.WithDefault() != domain.TaskImplementation || i.ProjectID != candidate.Project || i.ObsoleteAgents {
			return domain.ErrWorkQueueConflict
		}
		n, err := s.qw.RequireImplementationApproval(ctx, gen.RequireImplementationApprovalParams{ID: candidate.Item, Revision: candidate.ItemRevision, Reason: approvalRequired, Now: time.Now().UTC()})
		return queueChanged(n, err)
	}
	if candidate.State != AdoptionReady || candidate.token == "" {
		return domain.ErrTaskUnsettled
	}
	id := candidate.Root
	var rec domain.SessionRecord
	var current ImplementationCandidate
	err := s.WorkflowRead(ctx, func(q *gen.Queries) error {
		var err error
		current, rec, err = implementationCandidate(ctx, q, id)
		return err
	})
	if err != nil {
		return err
	}
	if current.State == AdoptionPreserve && current.Ref == domain.ImplementationWorkflow {
		return nil
	}
	if current != candidate {
		return domain.ErrTaskChanged
	}
	// Resolve outside the mutation lease and SQLite writer. Never bind a
	// supplied graph or use today's project defaults to rewrite the task.
	selection := switchSelection(rec, "")
	selection.Task, selection.Queued = domain.TaskImplementation, candidate.Item != ""
	if selection.Queued {
		i, ok, err := s.GetWorkQueueItem(ctx, candidate.Item)
		if err != nil {
			return err
		}
		if !ok || i.Revision != candidate.ItemRevision {
			return domain.ErrWorkQueueConflict
		}
		selection = queueSelection(&i, false, "", "", nil)
	}
	ref, launch, err := s.ResolveRootWorkflow(ctx, rec.ProjectID, rec.Kind, rec.TaskParentID, selection)
	if err != nil {
		return err
	}
	scoped, release, err := s.TryAcquireTaskMutation(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	return s.taskWrite(scoped, id, func(ctx context.Context, q *gen.Queries) error {
		next, _, err := implementationCandidate(ctx, q, id)
		if err != nil {
			return err
		}
		if next.State == AdoptionPreserve && next.Ref == ref {
			return nil
		}
		if next != candidate {
			return domain.ErrTaskChanged
		}
		// A hold permits only a dormant binding. Every open task must also
		// pass the ordinary execution checks at the point of mutation.
		if !next.Held {
			if err := AdmitWorkflow(ctx, q, id); err != nil {
				return err
			}
		}
		if candidate.Item != "" {
			n, err := q.AdoptImplementationItem(ctx, gen.AdoptImplementationItemParams{
				ID: candidate.Item, Revision: candidate.ItemRevision, Root: string(id), Cycle: candidate.Cycle,
				Ref: ref, Snapshot: launch.Snapshot, Now: time.Now().UTC(), ShutdownGeneration: next.shutdownGeneration,
			})
			if err := queueChanged(n, err); err != nil {
				return err
			}
			if next.shutdownGeneration > 0 {
				if err := q.ClearWorkQueuePause(ctx, candidate.Item); err != nil {
					return err
				}
			}
			launch.Item = candidate.Item
			launch.RequestID = domain.WorkQueueLeadRequestID(candidate.Item)
		}
		if err := saveGraph(ctx, q, launch); err != nil {
			return err
		}
		return bindWorkflow(ctx, q, id, ref, launch, true)
	})
}

// ReconcileImplementationOwners runs before queue recovery on boot. Later
// passes visit only unbound live roots (including explicit reopens). A failed
// compare-and-set leaves the candidate fenced for a fresh inventory.
func (s *Store) ReconcileImplementationOwners(ctx context.Context, startup bool) error {
	var candidates []ImplementationCandidate
	var err error
	if startup {
		candidates, err = s.ImplementationInventory(ctx)
	} else {
		err = s.WorkflowRead(ctx, func(q *gen.Queries) error {
			ids, err := q.PendingImplementationRoots(ctx)
			if err != nil {
				return err
			}
			for _, id := range ids {
				candidate, _, err := implementationCandidate(ctx, q, id)
				if err != nil {
					return err
				}
				candidates = append(candidates, candidate)
			}
			return nil
		})
	}
	if err != nil {
		return err
	}
	for _, c := range candidates {
		switch c.State {
		case AdoptionReady, AdoptionReview:
			if err := s.AdoptImplementation(ctx, c); err != nil {
				slog.WarnContext(ctx, "Implementation ownership deferred", "task", c.Root, "item", c.Item, "error", err)
			}
		case AdoptionBlocked:
			if startup {
				slog.WarnContext(ctx, "Implementation needs reconciliation", "task", c.Root, "item", c.Item, "reason", c.Reason)
			}
		}
	}
	return ctx.Err()
}

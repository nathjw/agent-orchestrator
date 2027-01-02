package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/aoagents/agent-orchestrator/backend/internal/attachmentstore"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// The digest in a submitted settings object is never trusted. Resolve again
// when a draft becomes executable or its inputs are edited.
func (s *Store) queueSnapshot(ctx context.Context, item *domain.WorkQueueItem) (domain.WorkflowLaunch, error) {
	settings := &item.Settings
	// A publisher key must name an explicit panel workflow before defaulting.
	key := settings.WorkflowPanelKey
	settings.WorkflowPanelKey = ""
	if key != "" && (settings.WorkflowRef == "" || !settings.AutoReview || settings.TaskType.WithDefault() != domain.TaskImplementation) {
		return domain.WorkflowLaunch{}, fmt.Errorf("%w: %w", domain.ErrWorkQueueWorkflow, domain.ErrPanelChanged)
	}
	// Empty briefs are stored only on workflow drafts. Resolve their
	// editable selection now, but leave incomplete input checks for approval.
	if !item.Draft || strings.TrimSpace(item.Prompt) == "" {
		selected, err := queueSelection(item, true, "", "", nil).ForRoot(domain.KindWorker, "")
		if err != nil {
			return domain.WorkflowLaunch{}, err
		}
		settings.WorkflowRef = selected.Ref
	}
	readerKey := item.WorkflowReaderKey
	item.WorkflowReaderKey = ""
	if readerKey != "" && (item.Draft || settings.WorkflowRef == "") {
		return domain.WorkflowLaunch{}, fmt.Errorf("%w: reader verification requires an executable workflow", domain.ErrWorkQueueWorkflow)
	}
	settings.WorkflowSnapshot = ""
	expected := settings.WorkflowPublisher
	settings.WorkflowPublisher = nil
	if settings.WorkflowRef == "" {
		return domain.WorkflowLaunch{}, nil
	}
	if err := settings.TaskType.ValidateWorkflow(settings.WorkflowRef); err != nil {
		return domain.WorkflowLaunch{}, err
	}
	l, err := s.ResolveWorkflow(ctx, item.ProjectID, queueSelection(item, true, readerKey, key, expected))
	if err != nil {
		var invalid workflowSelectionError
		if !errors.As(err, &invalid) {
			return domain.WorkflowLaunch{}, err
		}
		return domain.WorkflowLaunch{}, fmt.Errorf("%w: %s (%s): %w", domain.ErrWorkQueueWorkflow, settings.WorkflowRef, settings.TaskType.WithDefault(), err)
	}
	if l.Publisher.Approved() {
		settings.WorkflowPublisher = &l.Publisher
	}
	settings.WorkflowSnapshot = l.Snapshot
	return l, nil
}

func queueSelection(item *domain.WorkQueueItem, assign bool, readerKey, key string, expected *domain.WorkflowPublisher) workflow.Selection {
	settings := &item.Settings
	lead := settings.Lead
	cfg := lead.AgentConfig
	return workflow.Selection{
		Assign: assign, Prompt: item.Prompt, FileCount: workflow.QueueFileCount(item.Attachments),
		ReaderKey: readerKey, PanelKey: key, Publisher: expected, Draft: item.Draft,
		Review: &workflow.ReviewerSelection{Worker: string(lead.Harness), AutoReview: &settings.AutoReview,
			Reviewers: append([]domain.ReviewerConfig{settings.Reviewer}, settings.AdditionalReviewers...)},
		Ref: settings.WorkflowRef, Task: settings.TaskType, Harness: string(lead.Harness), Model: cfg.Model,
		Effort: cfg.Effort, Permissions: string(cfg.Permissions), Queued: true, Merge: settings.AutoMerge,
	}
}

func saveGraph(ctx context.Context, q *gen.Queries, l domain.WorkflowLaunch) error {
	if l.Graph == "" {
		return nil
	}
	return q.SaveWorkflowSnapshot(ctx, gen.SaveWorkflowSnapshotParams{Digest: l.Snapshot, Graph: l.Graph})
}

func selectWorkflow(ctx context.Context, q *gen.Queries, rec domain.SessionRecord, attach bool) error {
	if rec.WorkflowRef == "" {
		return nil
	}
	l := rec.WorkflowLaunch
	if rec.TaskParentID != "" || rec.Kind != domain.KindWorker || rec.TaskType.ValidateWorkflow(rec.WorkflowRef) != nil || l.Snapshot == "" {
		return domain.ErrTaskTypeIneligible
	}
	if l.Item != "" {
		row, err := q.GetWorkQueueItem(ctx, l.Item)
		if err != nil {
			return err
		}
		i, err := itemFromGen(row)
		if err != nil {
			return err
		}
		if i.Settings.WorkflowSnapshot != l.Snapshot || i.Settings.WorkflowRef != rec.WorkflowRef || i.ProjectID != rec.ProjectID || i.CancelRequested || i.State != "in_progress" || rec.ClientRequestID != domain.CoordinationWorkDeliveryID(domain.WorkQueueLeadRequestID(l.Item)) {
			return domain.ErrWorkQueueConflict
		}
	}
	if l.Reviewers != nil {
		// A checked direct launch can also pin native reviewers, including
		// with Auto Review off. Panel adoption still requires its publisher.
		if attach || l.Item != "" || rec.TaskType.WithDefault() != domain.TaskImplementation || len(l.Reviewers.Reviewers) == 0 ||
			l.NativeReviewers && rec.ExpectedLaunchDefaultsKey == "" ||
			!l.NativeReviewers && (!rec.AutoReviewEnabled || !l.Publisher.Approved()) {
			return domain.ErrPanelChanged
		}
		if err := writeTaskReviewers(ctx, q, rec.ID, *l.Reviewers); err != nil {
			return err
		}
	}
	if err := saveGraph(ctx, q, l); err != nil {
		return err
	}
	for i, file := range l.Files {
		// Only a display name belongs in a new input ID. Existing IDs are
		// read verbatim from their immutable workflow_inputs rows.
		name := path.Base(strings.ReplaceAll(file.Path, "\\", "/"))
		if name == "." || name == ".." || name == "/" || strings.TrimSpace(name) == "" || len(file.Content) == 0 || len(file.Content) > attachmentstore.MaxFileBytes {
			return fmt.Errorf("invalid workflow attachment %d", i+1)
		}
		err := q.SaveWorkflowInput(ctx, gen.SaveWorkflowInputParams{Root: string(rec.ID), Position: int64(i), Path: name, Sha: fmt.Sprintf("%x", sha256.Sum256(file.Content)), Content: file.Content})
		if err != nil {
			return err
		}
	}
	if !attach && l.ReserveChatOpening {
		n, err := q.ReserveWorkflowChatOpening(ctx, gen.ReserveWorkflowChatOpeningParams{Root: string(rec.ID), Sender: string(l.Sender), ReservedAt: rec.CreatedAt})
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrTaskChanged
		}
	}
	return bindWorkflow(ctx, q, rec.ID, rec.WorkflowRef, l, attach)
}

func bindWorkflow(ctx context.Context, q *gen.Queries, id domain.SessionID, ref string, l domain.WorkflowLaunch, attach bool) error {
	n, err := q.SelectWorkflow(ctx, gen.SelectWorkflowParams{WorkflowRef: ref, Snapshot: l.Snapshot, Item: l.Item, RequestID: l.RequestID, Brief: l.Brief, Root: string(id), Provisioned: attach})
	if err == nil && n != 1 {
		return domain.ErrTaskChanged
	}
	return err
}

// DirectWorkflowBrief excludes coordination and queue launches, which have
// their own durable delivery identities and file ownership.
func (s *Store) DirectWorkflowBrief(ctx context.Context, id domain.SessionID) (string, error) {
	owner, err := s.WorkflowOwner(ctx, id)
	if err != nil || owner.Executor != "engine" || !owner.Provisioned || owner.RunID == "" || owner.Item != "" || owner.RequestID != "" {
		return "", err
	}
	return owner.Brief, nil
}

// WorkflowChatOpening returns the pending first position for this epoch.
// No reservation is created on restore, fork or an empty interactive start.
func (s *Store) WorkflowChatOpening(ctx context.Context, id domain.SessionID) (domain.SessionID, bool, error) {
	opening, err := s.qr.WorkflowChatOpening(ctx, string(id))
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return domain.SessionID(opening.Sender), err == nil, err
}

// WorkflowOpeningUnadmitted is conclusive only for the original epoch.
// AppendUserMessage takes the reservation and writes the keyed turn atomically.
func (s *Store) WorkflowOpeningUnadmitted(ctx context.Context, id domain.SessionID, epoch int64) (bool, error) {
	return s.qr.WorkflowOpeningUnadmitted(ctx, gen.WorkflowOpeningUnadmittedParams{Root: string(id), Epoch: epoch})
}

func (s *Store) WorkflowChatInputAccepted(ctx context.Context, id domain.SessionID, request string) (bool, error) {
	return s.qr.WorkflowChatInputAccepted(ctx, gen.WorkflowChatInputAcceptedParams{
		Root: string(id), RequestID: request, DeliveryID: domain.CoordinationWorkDeliveryID(request),
	})
}

func (s *Store) WorkflowChatDrainPending(ctx context.Context, id domain.SessionID) (bool, error) {
	return s.qr.WorkflowChatDrainPending(ctx, string(id))
}

func (s *Store) ProvisionWorkflow(ctx context.Context, id domain.SessionID, brief string, assign bool) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		assign = assign && strings.TrimSpace(brief) != ""
		if !assign {
			if _, err := q.TakeWorkflowChatOpening(ctx, string(id)); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}
		n, err := q.ProvisionWorkflow(ctx, gen.ProvisionWorkflowParams{Root: string(id), Brief: brief, Assign: assign})
		if err != nil {
			return err
		}
		if n != 1 {
			return domain.ErrTaskChanged
		}
		if err := q.CommitReadyAutomation(ctx, id); err != nil {
			return err
		}
		_, err = q.CommitClientRequestSession(ctx, id)
		return err
	})
}

// BlockWorkflowQueueItem records the receiver result in the same transaction
// as the visible diagnostic. A human retry can clear the latter immediately.
func (s *Store) BlockWorkflowQueueItem(ctx context.Context, item domain.WorkQueueItem, effectKey, reason string, requireNoPR bool) error {
	return s.WorkflowWrite(ctx, item.LeadSessionID, func(q *gen.Queries) error {
		if err := AdmitWorkflow(ctx, q, item.LeadSessionID); err != nil {
			return err
		}
		// Claiming a PR does not change the queue revision. Revalidate
		// missing-PR evidence before committing either the block or its receipt.
		if requireNoPR {
			prs, err := q.ListPRsBySession(ctx, item.LeadSessionID)
			if err != nil {
				return err
			}
			if len(prs) != 0 {
				return domain.ErrWorkQueueConflict
			}
		}
		n, err := q.RecordWorkflowQueueBlock(ctx, gen.RecordWorkflowQueueBlockParams{EffectKey: effectKey, ID: item.ID, Revision: item.Revision})
		if err := queueChanged(n, err); err != nil {
			return err
		}
		n, err = q.BlockWorkflowQueueItem(ctx, gen.BlockWorkflowQueueItemParams{ID: item.ID, Revision: item.Revision, Error: reason})
		return queueChanged(n, err)
	})
}

func (s *Store) WorkflowQueueBlocked(ctx context.Context, effectKey, item string, revision int64) (bool, error) {
	return s.qr.WorkflowQueueBlocked(ctx, gen.WorkflowQueueBlockedParams{EffectKey: effectKey, Item: item, Revision: revision})
}

func (s *Store) PriorWorkflowReceipt(ctx context.Context, root domain.SessionID) (string, error) {
	id, err := s.qr.PriorWorkflowReceipt(ctx, string(root))
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// WorkflowHostTask returns the lifecycle and run identity used by the
// workflow host. Planning needs output readiness and an in-flight task
// operation needs the full snapshot. Keep those on the detailed read path.
func (s *Store) WorkflowHostTask(ctx context.Context, id domain.SessionID, planning bool) (domain.TaskWorkflow, bool, error) {
	if planning {
		return s.GetTaskWorkflow(ctx, id)
	}
	row, err := s.preparedReads.WorkflowHostTask(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TaskWorkflow{}, false, nil
	}
	if err != nil {
		return domain.TaskWorkflow{}, false, err
	}
	if row.Operating {
		return s.GetTaskWorkflow(ctx, id)
	}
	task := taskWorkflowFromRow(row.TaskWorkflow)
	task.WorkflowRun = row.RunID
	return task, true, nil
}

func (s *Store) LiveWorkflows(ctx context.Context) ([]gen.WorkflowOwner, error) {
	return s.preparedReads.LiveWorkflows(ctx)
}
func (s *Store) WorkflowOwner(ctx context.Context, id domain.SessionID) (gen.WorkflowOwner, error) {
	return s.qr.WorkflowOwner(ctx, id)
}
func (s *Store) WorkflowRun(ctx context.Context, id string) (gen.WorkflowRun, error) {
	return s.preparedReads.GetWorkflowRun(ctx, id)
}
func (s *Store) WorkflowGraph(ctx context.Context, digest string) (string, error) {
	return s.preparedReads.WorkflowGraph(ctx, digest)
}

func (s *Store) workflowStatus(ctx context.Context, q *gen.Queries, t *domain.TaskWorkflow) error {
	owner, err := q.WorkflowOwner(ctx, t.TaskID)
	if err != nil {
		return err
	}
	t.Executor, t.WorkflowRef, t.WorkflowRun = owner.Executor, owner.WorkflowRef, owner.RunID
	if owner.Executor != "engine" {
		if owner.Executor == "legacy" && (t.Lifecycle == domain.TaskOpen || t.Lifecycle == domain.TaskOnHold) {
			c, _, err := implementationCandidate(ctx, q, t.TaskID)
			if err == nil && (c.State == AdoptionBlocked || c.State == AdoptionReady) {
				t.WaitReason = "Implementation workflow pending"
				t.NextAction = c.Reason
				if t.NextAction == "" {
					t.NextAction = "Wait for the host to attach the workflow. Check host logs if this persists."
				}
			}
		}
		return nil
	}
	held := t.Lifecycle == domain.TaskOnHold
	// Keep warning identities intact for queue supervision. A hold replaces
	// any instructions to act, never the warning itself.
	warning := func(reason, action string) {
		t.WaitReason, t.NextAction = reason, action
		if held {
			t.NextAction = "The task is on hold."
		}
	}
	if owner.RunID == "" && t.Epoch > 1 {
		if _, err := q.PriorWorkflowReceipt(ctx, owner.Root); err == nil {
			warning("Unconfirmed workflow receipt from a previous run", "Check delivery before retrying.")
			return nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	var cmds []gen.WorkflowCommand
	reasons := make(map[string]bool)
	var inspection, checking, claimed, pending bool
	var ended *gen.EndedWorkflowCheckpointRow
	if owner.RunID != "" {
		cmds, err = q.OpenWorkflowCommands(ctx, owner.RunID)
		if err != nil {
			return err
		}
		for _, cmd := range cmds {
			switch cmd.Status {
			case "inspection", "checking":
				var effect struct{ Name string }
				if gob.NewDecoder(bytes.NewReader(cmd.Request)).Decode(&effect) == nil && effect.Name == "ao.merge" {
					warning(workflow.MergeUnconfirmed, workflow.MergeLookupAction)
					return nil
				}
				inspection = inspection || cmd.Status == "inspection"
				checking = checking || cmd.Status == "checking"
			case "claimed":
				// Retirement cannot cancel an already dispatched request.
				claimed = true
			case "pending":
				pending = pending || !cmd.Superseded
			}
		}
		// An inactive execution may leave the task open. Consult only its own
		// checkpoint, before applying the generic idle/assignment fallbacks.
		data, err := q.EndedWorkflowCheckpoint(ctx, gen.EndedWorkflowCheckpointParams{ID: owner.RunID, Root: owner.Root, Snapshot: owner.Snapshot})
		switch {
		case err == nil:
			ended = &data
		case !errors.Is(err, sql.ErrNoRows):
			return err
		default:
			raw, err := q.WorkflowStatus(ctx, owner.RunID)
			if err != nil {
				return err
			}
			var waits []workflow.Transition
			if err = json.Unmarshal([]byte(raw), &waits); err != nil {
				return err
			}
			for _, w := range waits {
				reasons[w.Reason] = true
			}
		}
	}
	// An archived task can still have a live run until the host observes the stop.
	stopped := ended != nil || t.Lifecycle == domain.TaskArchived
	switch {
	case reasons[workflow.MergeIntervention] && (t.Lifecycle == domain.TaskOpen || held):
		warning(workflow.MergeIntervention, workflow.MergeInterventionAction)
		return nil
	case inspection || stopped && (claimed || checking):
		warning("Unconfirmed workflow receipt", "Check delivery before retrying.")
		return nil
	case reasons["delivery_unknown"]:
		warning("Delivery unconfirmed", "Check delivery before retrying.")
		return nil
	case owner.Problem != "":
		// The stored diagnostic can contain a provider or validation error.
		switch {
		case owner.ObsoleteAgents:
			warning("Workflow agents need attention", "Check outstanding deliveries and the shared checkout.")
		case strings.Contains(owner.Problem, "GitHub publisher"):
			warning("Workflow publisher unavailable", "Check GitHub sign-in and the approved workflow selection.")
		default:
			warning("Workflow setup needs attention", "Check the pinned workflow and host settings.")
		}
		return nil
	case ended != nil:
		t.WaitReason = endedWorkflowReason(t, owner, *ended)
		switch t.Lifecycle {
		case domain.TaskOpen:
			t.NextAction = "The task is still open."
		case domain.TaskOnHold:
			t.NextAction = "The task is on hold."
		case domain.TaskCompleted:
			t.NextAction = "The task is complete."
		case domain.TaskArchived:
			t.NextAction = "The task is archived."
		}
		return nil
	case t.Lifecycle == domain.TaskArchived:
		t.WaitReason = "Task archived"
		return nil
	case t.Lifecycle == domain.TaskCompleted:
		t.WaitReason = "Task complete"
		return nil
	}
	session, err := q.WorkflowSummaryLead(ctx, t.TaskID)
	if err != nil {
		return err
	}
	if session.ProvisionState == domain.SessionProvisionFailed {
		warning("Lead setup failed", "Check the task setup on the host.")
		return nil
	}
	// A failed tracked launch is a resolved receipt. Keep the failure
	// actionable until the lead receives new input or its lifecycle changes.
	if owner.RunID != "" && owner.RequestID != "" && owner.Item == "" && t.Epoch == 1 {
		w, err := q.GetCoordinationWork(ctx, owner.RequestID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if w.TargetSessionID == owner.Root && w.Operation == "spawn" && w.Phase == "finished" && w.Outcome == "failed" && !w.DispatchStartedAt.Valid && !w.AcceptedAt.Valid {
			if !session.LatestUserPromptAt.Valid || !session.LatestUserPromptAt.Time.After(w.CompletedAt.Time) {
				action := "Check the tracked request and send the brief manually"
				if w.TargetMode == string(domain.SessionModeTUI) {
					action = "Relaunch the Terminal and send the brief manually"
				}
				warning("Lead assignment failed before dispatch", action)
				return nil
			}
		}
	}
	gate, stale, err := workflowDecisions(ctx, q, t.TaskID, cmds)
	if err != nil {
		return err
	}
	switch {
	case gate:
		warning("A decision is pending", "Open Run to review the question.")
	case stale:
		warning("Decision evidence changed", "Wait for updated evidence before deciding.")
	case checking:
		warning("Checking a workflow receipt", "Wait for confirmation before retrying.")
	case held:
		t.WaitReason = "Task on hold"
		if owner.RunID != "" {
			t.NextAction = "The workflow is paused."
		} else if t.Epoch == 1 {
			_, err := q.PriorWorkflowRun(ctx, gen.PriorWorkflowRunParams{Root: owner.Root, Snapshot: owner.Snapshot})
			if errors.Is(err, sql.ErrNoRows) {
				t.NextAction = "The workflow hasn’t started."
			}
		}
	case session.CostHold != 0:
		t.WaitReason = "Budget hold"
		if session.GroupResumeRequired != 0 {
			t.NextAction = "The task group is waiting to resume."
		}
	case session.TaskAgentLocked:
		t.WaitReason = "Lead locked"
	case owner.RunID == "":
		t.WaitReason = "Preparing lead"
	case reasons["stale_input"] || reasons["requires_fresh_settlement"]:
		t.WaitReason = "Waiting for updated evidence"
	case pending || claimed:
		t.WaitReason = "Workflow in progress"
	case reasons["awaiting ao.planAccepted"]:
		t.WaitReason, t.NextAction = "Waiting for Planning acceptance", "Review the plan in task results."
	case reasons["member_active"] &&
		session.ActivityState == domain.ActivityActive && !session.TaskAgentStopPending && !session.IsTerminated && !session.HibernatedAt.Valid:
		t.WaitReason = "Waiting for the agent to finish"
	default:
		// Auto Review can report not_idle before it checks for pending reviews.
		// Only describe missing PRs from a complete task-wide read.
		t.WaitReason = "Task open"
		if session.TaskType == string(domain.TaskImplementation) && reasons["awaiting ao.taskCompleted"] {
			if prs, err := q.ListTaskDeliveryPRs(ctx, t.TaskID); err == nil && len(prs) == 0 {
				t.NextAction = "No pull request has been recorded."
			}
		}
	}
	return nil
}

func endedWorkflowReason(t *domain.TaskWorkflow, owner gen.WorkflowOwner, data gen.EndedWorkflowCheckpointRow) string {
	if data.Epoch != t.Epoch {
		return "Earlier run"
	}
	reason := "Run ended"
	var state workflow.RunState
	if gob.NewDecoder(bytes.NewReader(data.Checkpoint)).Decode(&state) == nil && state.Run == owner.RunID && state.Plan == owner.Snapshot {
		switch state.Outcome {
		case "success":
			reason = "Run complete"
		case "stopped":
			reason = "Run stopped"
		case "insufficient", "rejected", "exhausted":
			reason = "Run ended · " + state.Outcome
			if exit := state.Exit; exit != nil && exit.Reason != "" {
				reason += " · " + exit.Reason
			}
		}
	}
	return reason
}

// A new PR observation may already have invalidated a gate before the
// workflow retires it. A current decision wins over another, stale gate.
func workflowDecisions(ctx context.Context, q *gen.Queries, root domain.SessionID, cmds []gen.WorkflowCommand) (bool, bool, error) {
	var stale bool
	var heads map[string]string
	for _, cmd := range cmds {
		if cmd.Status != "gate" || cmd.Superseded {
			continue
		}
		var e struct{ Subjects []workflow.Subject }
		if gob.NewDecoder(bytes.NewReader(cmd.Request)).Decode(&e) != nil {
			stale = true
			continue
		}
		current := true
		for _, sub := range e.Subjects {
			if !strings.HasPrefix(sub.Scope, "pr/") && !strings.HasPrefix(sub.Scope, "pr-base/") {
				continue
			}
			if heads == nil {
				prs, err := q.ListPRsBySession(ctx, root)
				if err != nil {
					return false, false, err
				}
				heads = make(map[string]string)
				for _, pr := range prs {
					if pr.HeadSha != "" {
						target := workflow.Target{URL: pr.URL, HeadSHA: pr.HeadSha, Terminal: pr.IsMerged != 0 || pr.IsClosed != 0}
						heads["pr/"+pr.URL] = target.Subject(nil).Identity
						heads["pr-base/"+pr.URL] = pr.BaseSha
					}
				}
			}
			if heads[sub.Scope] != sub.Identity {
				current = false
				break
			}
		}
		if current {
			return true, false, nil
		}
		stale = true
	}
	return false, stale, nil
}

func (s *Store) WorkflowInputs(ctx context.Context, id domain.SessionID) ([]any, []string, error) {
	rows, err := s.qr.WorkflowInputs(ctx, string(id))
	if err != nil {
		return nil, nil, err
	}
	paths := make([]string, 0, len(rows))
	refs := make([]any, 0, len(rows))
	for _, row := range rows {
		paths = append(paths, attachmentstore.WorkspaceDir+"/"+path.Base(row.Path))
		refs = append(refs, workflow.Ref{Kind: "Artifact", ID: "input/" + row.Path + "/" + row.Sha})
	}
	return refs, paths, nil
}

// CheckWorkflowStart rechecks the approved snapshot before occupying a lane. Never replace
// the selection with a fresh binding when the host configuration changed.
func (s *Store) CheckWorkflowStart(ctx context.Context, i domain.WorkQueueItem) error {
	cfg := i.Settings
	if cfg.WorkflowRef == "" {
		if cfg.TaskType.WithDefault() == domain.TaskImplementation {
			return fmt.Errorf("%w: %s", domain.ErrWorkQueueWorkflow, approvalRequired)
		}
		return nil
	}
	raw, err := s.WorkflowGraph(ctx, cfg.WorkflowSnapshot)
	if err != nil {
		return err
	}
	p, err := workflow.PinnedImplementation(raw, cfg.WorkflowSnapshot, cfg.WorkflowRef, true, cfg.AutoMerge)
	if err != nil {
		return err
	}
	if err = p.CheckAssignment(i.Prompt, workflow.QueueFileCount(i.Attachments)); err != nil {
		return err
	}
	if err = s.workflowAccess(ctx, i.ProjectID, p, &workflow.ReviewerSelection{AutoReview: &cfg.AutoReview, Reviewers: append([]domain.ReviewerConfig{cfg.Reviewer}, cfg.AdditionalReviewers...)}, nil); err != nil {
		return err
	}
	for _, agent := range p.RequiredReaders(cfg.AutoReview) {
		if err := s.CheckPinnedAgent(ctx, i.ProjectID, p.Role(agent.Key())); err != nil {
			return fmt.Errorf("%s: %w", agent.Role, err)
		}
	}
	if err = s.CheckWorkflowAgents(ctx, p, cfg.AutoReview); err != nil {
		return err
	}
	if cfg.AutoReview && len(p.PanelRoles()) > 0 {
		current, err := s.currentPublisher(ctx)
		if err != nil {
			return err
		}
		return p.Publisher().Check(current)
	}
	return nil
}

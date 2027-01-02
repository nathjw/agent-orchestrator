package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// ---- sessions ----

// CreateSession assigns a per-project identity or a global standalone identity
// and inserts the record. The next-num read and insert share writeMu, so two
// concurrent creates cannot collide.
func (s *Store) CreateSession(ctx context.Context, rec domain.SessionRecord) (domain.SessionRecord, error) {
	created, _, err := s.createSession(ctx, rec)
	return created, err
}

// CreateClientRequestSession atomically decides which session owns a request
// key. The caller launches only when fresh is true.
func (s *Store) CreateClientRequestSession(ctx context.Context, rec domain.SessionRecord) (domain.SessionRecord, bool, error) {
	if rec.ClientRequestID == "" || rec.ClientRequestHash == "" {
		return domain.SessionRecord{}, false, fmt.Errorf("client request id and hash are required")
	}
	return s.createSession(ctx, rec)
}

// GetSessionByClientRequestID finds the session created for a retryable request.
func (s *Store) GetSessionByClientRequestID(ctx context.Context, key string) (domain.SessionRecord, bool, error) {
	return s.getSessionByClientRequestID(ctx, s.qr, key)
}

func (s *Store) getSessionByClientRequestID(ctx context.Context, q *gen.Queries, key string) (domain.SessionRecord, bool, error) {
	row, err := q.GetClientRequestSession(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SessionRecord{}, false, nil
	}
	if err != nil {
		return domain.SessionRecord{}, false, fmt.Errorf("find client request %s: %w", key, err)
	}
	session, err := q.GetSession(ctx, row.ID)
	if err != nil {
		return domain.SessionRecord{}, false, fmt.Errorf("load client request session %s: %w", row.ID, err)
	}
	rec := rowToRecord(session)
	rec.ClientRequestID = key
	rec.ClientRequestMode = domain.SessionMode(row.LaunchMode)
	rec.ClientRequestHash = row.ClientRequestHash
	rec.ClientRequestCommitted = row.ClientRequestCommitted
	return rec, true, nil
}

// CommitClientRequestSession marks a successfully launched session replayable.
func (s *Store) CommitClientRequestSession(ctx context.Context, id domain.SessionID) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		rows, err := q.CommitClientRequestSession(ctx, id)
		if err != nil {
			return fmt.Errorf("commit client request session %s: %w", id, err)
		}
		if rows != 1 {
			return fmt.Errorf("client request session %s is missing", id)
		}
		return nil
	})
}

// ParkQueuedLead retains a never-launched queue lead across a budget stop.
// Commit the request and the workspace together. A retry must find the same
// exited lead and must never recreate a controller or deliver the old prompt.
func (s *Store) ParkQueuedLead(ctx context.Context, id domain.SessionID, request string, metadata domain.SessionMetadata, now time.Time) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		row, err := q.GetSession(ctx, id)
		if err != nil {
			return err
		}
		rec := rowToRecord(row)
		if !strings.HasPrefix(request, "work:queue-lead-") || row.ClientRequestID != request || row.ClientRequestCommitted ||
			!rec.TaskCostLimitReached || rec.Metadata.RuntimeHandleID != "" || rec.Metadata.RuntimeLaunchID != "" ||
			rec.Metadata.ControllerGeneration != "" || rec.Metadata.ProviderConversationID != "" ||
			rec.IsTerminated || metadata.WorkspacePath == "" {
			return domain.ErrSessionChanged
		}
		rec.Metadata.WorkspacePath, rec.Metadata.WorkspaceRepoPath, rec.Metadata.Branch = metadata.WorkspacePath, metadata.WorkspaceRepoPath, metadata.Branch
		rec.Metadata.Model, rec.Metadata.Effort = metadata.Model, metadata.Effort
		rec.Metadata.DiffBaseSHA, rec.Metadata.DiffBaseRef = metadata.DiffBaseSHA, metadata.DiffBaseRef
		rec.Activity.State, rec.UpdatedAt = domain.ActivityExited, now
		if err := updateSessionRow(ctx, q, rec); err != nil {
			return err
		}
		// A group stop consumes the never-started assignment. Keep its
		// workspace and monitor future work only after explicit resume.
		if rec.WorkflowRef != "" {
			if _, err := q.TakeWorkflowChatOpening(ctx, string(id)); err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			n, err := q.ParkQueuedWorkflow(ctx, string(id))
			if err != nil {
				return err
			}
			if n != 1 {
				return domain.ErrSessionChanged
			}
		}
		n, err := q.CommitClientRequestSession(ctx, id)
		if err == nil && n != 1 {
			return domain.ErrSessionChanged
		}
		return err
	})
}

// CreateAutomationSession reports whether it inserted the seed. Callers must
// not continue launching when fresh=false unless the returned row carries the
// durable launch-complete marker.
func (s *Store) CreateAutomationSession(ctx context.Context, rec domain.SessionRecord) (domain.SessionRecord, bool, error) {
	if rec.AutomationRunID == nil {
		return domain.SessionRecord{}, false, fmt.Errorf("automation run id is required")
	}
	return s.createSession(ctx, rec)
}

func (s *Store) createSession(ctx context.Context, rec domain.SessionRecord) (domain.SessionRecord, bool, error) {
	type creation struct {
		record domain.SessionRecord
		fresh  bool
	}
	insert := func(ctx context.Context, q *gen.Queries) (creation, error) {
		if rec.TaskParentID != "" {
			parent, err := q.GetSession(ctx, rec.TaskParentID)
			if err != nil {
				return creation{}, err
			}
			if parent.AutomationInvocation || parent.TaskParentID.Valid || parent.Kind != domain.KindWorker || projectIDValue(parent.ProjectID) != rec.ProjectID {
				return creation{}, errors.New("additional agents require a root task in the same project")
			}
			if err := requireTaskExecution(ctx, q, rec.TaskParentID); err != nil {
				return creation{}, err
			}
		}
		record, fresh, err := s.createSessionLocked(ctx, q, rec)
		return creation{record, fresh}, err
	}
	if rec.TaskParentID != "" {
		result, err := taskWrite(ctx, s, rec.TaskParentID, insert)
		return result.record, result.fresh, err
	}
	if err := s.writeMu.LockContext(ctx); err != nil {
		return domain.SessionRecord{}, false, err
	}
	defer s.writeMu.Unlock()
	var result creation
	err := s.inTx(ctx, "create task", func(q *gen.Queries) error { var err error; result, err = insert(ctx, q); return err })
	return result.record, result.fresh, err
}

// Re-read through the write transaction. Chat preflight and workflow
// resolution may have outlived the defaults checked by the session manager.
func checkLaunchDefaults(ctx context.Context, q *gen.Queries, rec domain.SessionRecord) error {
	if rec.ExpectedLaunchDefaultsKey == "" {
		return nil
	}
	row, err := q.GetProject(ctx, rec.ProjectID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrTaskChanged
	}
	if err != nil {
		return err
	}
	if row.ArchivedAt.Valid || projectRowFromGen(row).WorkerLaunchDefaults(rec.Harness).Key != rec.ExpectedLaunchDefaultsKey {
		return domain.ErrTaskChanged
	}
	return nil
}

func (s *Store) createSessionLocked(ctx context.Context, q *gen.Queries, rec domain.SessionRecord) (domain.SessionRecord, bool, error) {
	if rec.ClientRequestID != "" {
		existing, found, err := s.getSessionByClientRequestID(ctx, q, rec.ClientRequestID)
		if err != nil || found {
			return existing, false, err
		}
	}
	if rec.AutomationInvocation && (rec.AutomationRunID == nil || rec.IssueID != "" || rec.TaskParentID != "" ||
		rec.WorkflowRef != "" || rec.AutoMergeEnabled || rec.InitialReviewPR != nil || rec.InitialTaskGroup != nil) {
		return domain.SessionRecord{}, false, domain.ErrTaskTypeIneligible
	}
	if rec.AutomationRunID != nil {
		existing, err := q.GetSessionByAutomationRunID(ctx, rec.AutomationRunID)
		if err == nil {
			if existing.AutomationInvocation != rec.AutomationInvocation {
				return domain.SessionRecord{}, false, domain.ErrSessionChanged
			}
			return rowToRecord(gen.GetSessionRow(existing)), false, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return domain.SessionRecord{}, false, fmt.Errorf("find session for automation run %s: %w", *rec.AutomationRunID, err)
		}
		// Recheck after launch preflight, in the transaction reserving the session.
		snapshot, err := q.GetAutomationDispatch(ctx, *rec.AutomationRunID)
		if errors.Is(err, sql.ErrNoRows) || err == nil && (snapshot.ProjectID != string(rec.ProjectID) ||
			domain.RestrictedAutomation(snapshot.Target) != rec.AutomationInvocation || rec.AutomationInvocation && snapshot.Harness != string(rec.Harness)) {
			return domain.SessionRecord{}, false, domain.ErrSessionChanged
		}
		if err != nil {
			return domain.SessionRecord{}, false, err
		}
	}

	if err := checkLaunchDefaults(ctx, q, rec); err != nil {
		return domain.SessionRecord{}, false, err
	}

	var num int64
	var err error
	prefix := string(rec.ProjectID)
	if rec.ProjectID == "" {
		num, err = q.NextStandaloneSessionNum(ctx)
		prefix = standaloneSessionIDPrefix
	} else {
		num, err = q.NextSessionNum(ctx, optionalProjectID(rec.ProjectID))
	}
	if err != nil {
		return domain.SessionRecord{}, false, fmt.Errorf("next session num for %s: %w", rec.ProjectID, err)
	}
	// A deleted session's number is never handed out again.
	floor, err := q.GetSessionNumFloor(ctx, prefix)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return domain.SessionRecord{}, false, fmt.Errorf("session num floor for %s: %w", rec.ProjectID, err)
	}
	if num <= floor {
		num = floor + 1
	}
	for {
		rec.ID = domain.SessionID(fmt.Sprintf("%s-%d", prefix, num))
		exists, err := q.SessionIDExists(ctx, rec.ID)
		if err != nil {
			return domain.SessionRecord{}, false, fmt.Errorf("check session id %s: %w", rec.ID, err)
		}
		if !exists {
			break
		}
		num++
	}
	if rec.TaskParentID != "" {
		parent, err := q.GetSession(ctx, rec.TaskParentID)
		if err != nil {
			return domain.SessionRecord{}, false, err
		}
		if rec.TaskType != "" && rec.TaskType.WithDefault() != domain.TaskType(parent.TaskType).WithDefault() {
			return domain.SessionRecord{}, false, domain.ErrTaskChanged
		}
		rec.TaskType = domain.TaskType(parent.TaskType)
	}
	if err := rec.TaskType.ValidateKind(rec.Kind); err != nil {
		return domain.SessionRecord{}, false, err
	}
	rec.TaskType = rec.TaskType.WithDefault()
	if err := rec.TaskType.ValidateAutomation(rec.AutoReviewEnabled, rec.AutoMergeEnabled, rec.AutoInjectCI, rec.AutoInjectReview); err != nil {
		return domain.SessionRecord{}, false, err
	}
	if err := q.InsertSession(ctx, recordToInsert(rec, num)); err != nil {
		if rec.ClientRequestID != "" {
			existing, found, reloadErr := s.getSessionByClientRequestID(ctx, q, rec.ClientRequestID)
			if reloadErr == nil && found {
				return existing, false, nil
			}
		}
		if rec.AutomationRunID != nil {
			existing, reloadErr := q.GetSessionByAutomationRunID(ctx, rec.AutomationRunID)
			if reloadErr == nil {
				return rowToRecord(gen.GetSessionRow(existing)), false, nil
			}
		}
		return domain.SessionRecord{}, false, fmt.Errorf("insert session %s: %w", rec.ID, err)
	}
	if err := selectWorkflow(ctx, q, rec, false); err != nil {
		return domain.SessionRecord{}, false, err
	}
	if err := recordLaunchFacts(ctx, q, rec.ID, rec); err != nil {
		return domain.SessionRecord{}, false, err
	}
	if err := initialTaskGroup(ctx, q, rec.ID, rec); err != nil {
		return domain.SessionRecord{}, false, err
	}
	if rec.InitialReviewPR != nil {
		if rec.TaskType != domain.TaskPRReview || rec.TaskParentID != "" {
			return domain.SessionRecord{}, false, domain.ErrTaskTypeIneligible
		}
		if err := insertInitialReview(ctx, q, rec); err != nil {
			return domain.SessionRecord{}, false, err
		}
	}
	if rec.AutoMergeEnabled {
		if rec.TaskParentID != "" || rec.Kind != domain.KindWorker {
			return domain.SessionRecord{}, false, errors.New("auto merge requires a root task")
		}
		if err := q.SetTaskAutoMerge(ctx, gen.SetTaskAutoMergeParams{TaskID: string(rec.ID), Enabled: true, State: "pending", Reason: "Waiting for tracked PRs and merge guards"}); err != nil {
			return domain.SessionRecord{}, false, err
		}
	}
	if rec.MaxCostUSD != nil {
		if err := domain.ValidateMaxCost(rec.MaxCostUSD); err != nil {
			return domain.SessionRecord{}, false, err
		}
		if rec.TaskParentID != "" || rec.Kind != domain.KindWorker {
			return domain.SessionRecord{}, false, errors.New("cost limits require a root task")
		}
		if err := q.InsertTaskCostLimit(ctx, gen.InsertTaskCostLimitParams{TaskID: string(rec.ID), MaxCostUsd: sql.NullInt64{Int64: *rec.MaxCostUSD, Valid: true}}); err != nil {
			return domain.SessionRecord{}, false, err
		}
	}
	row, err := q.GetSession(ctx, rec.ID)
	if err != nil {
		return domain.SessionRecord{}, false, err
	}
	return rowToRecord(row), true, nil
}

// Persist creation-only facts in the same transaction as the session, before
// setup or a queued opening can outlive the original spawn request.
func recordLaunchFacts(ctx context.Context, q *gen.Queries, id domain.SessionID, rec domain.SessionRecord) error {
	if rec.SpawnParentID != "" {
		if err := q.InheritAutomationOrigin(ctx, gen.InheritAutomationOriginParams{Child: string(id), Parent: string(rec.SpawnParentID)}); err != nil {
			return err
		}
	}
	if !rec.CheckLaunchApproval {
		return nil
	}
	return q.MarkLaunchApprovalPending(ctx, gen.MarkLaunchApprovalPendingParams{SessionID: string(id), Harness: string(rec.Harness)})
}

func (s *Store) LaunchApprovalPending(ctx context.Context, id domain.SessionID, harness domain.AgentHarness) (bool, error) {
	n, err := s.qr.LaunchApprovalPending(ctx, gen.LaunchApprovalPendingParams{SessionID: string(id), Harness: string(harness)})
	return n != 0, err
}

func (s *Store) ClearLaunchApproval(ctx context.Context, id domain.SessionID, generation string) error {
	// Dispatch holds a controller lease. Settle only that generation without
	// waiting on a task operation which may itself be draining the controller.
	_, err := taskAcknowledgementWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		row, err := q.GetSession(ctx, id)
		if err != nil {
			return struct{}{}, err
		}
		if generation == "" || row.ControllerGeneration != generation {
			return struct{}{}, domain.ErrSessionChanged
		}
		return struct{}{}, q.ClearLaunchApproval(ctx, string(id))
	})
	return err
}

// SetSessionProvisionedWorkspace records the worktree as soon as it exists,
// ahead of the controller commit that writes the rest of the row.
func (s *Store) SetSessionProvisionedWorkspace(
	ctx context.Context,
	id domain.SessionID,
	branch, workspacePath, workspaceRepoPath string,
	now time.Time,
) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetSessionProvisionedWorkspace(ctx, gen.SetSessionProvisionedWorkspaceParams{
			Branch:            branch,
			WorkspacePath:     workspacePath,
			WorkspaceRepoPath: workspaceRepoPath,
			UpdatedAt:         now,
			ID:                id,
		})
		if err != nil {
			return false, fmt.Errorf("record provisioned workspace for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionTaskBranch records a background task branch rename on the session
// and its repository rows together. repoBranches maps each repository row to
// the branch its checkout holds, which after a failed undo can differ.
func (s *Store) SetSessionTaskBranch(ctx context.Context, id domain.SessionID, expectedBranch, branch string, repoBranches map[string]string, now time.Time) (bool, error) {
	var rows int64
	err := s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		var err error
		rows, err = q.SetSessionTaskBranch(ctx, gen.SetSessionTaskBranchParams{
			ID: id, ExpectedBranch: expectedBranch, Branch: branch, UpdatedAt: now,
		})
		for repo, repoBranch := range repoBranches {
			if err != nil || rows == 0 {
				return err
			}
			err = q.SetSessionWorktreeBranch(ctx, gen.SetSessionWorktreeBranchParams{SessionID: id, RepoName: repo, Branch: repoBranch})
		}
		return err
	})
	return err == nil && rows > 0, err
}

// SetSessionBranchNaming marks whether a task's generated branch name is still
// on the way.
func (s *Store) SetSessionBranchNaming(ctx context.Context, id domain.SessionID, naming bool) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		if err := q.SetSessionBranchNaming(ctx, gen.SetSessionBranchNamingParams{ID: id, BranchNaming: naming}); err != nil {
			return fmt.Errorf("record branch naming for %s: %w", id, err)
		}
		return nil
	})
}

// ClearSessionBranchNaming ends every branch naming a restart interrupted.
func (s *Store) ClearSessionBranchNaming(ctx context.Context) error {
	rows, err := s.qr.ListAllSessions(ctx, true)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if !row.BranchNaming {
			continue
		}
		_, err := taskWriteUnderLease(ctx, s, row.ID, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, row.ID) }, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
			return struct{}{}, q.SetSessionBranchNaming(ctx, gen.SetSessionBranchNamingParams{ID: row.ID, BranchNaming: false})
		})
		if err != nil && !errors.Is(err, domain.ErrTaskOperationActive) {
			return err
		}
	}
	return nil
}

// SetTaskPreparationBase records the immutable base only while the row is hidden.
func (s *Store) SetTaskPreparationBase(ctx context.Context, id domain.SessionID, baseSHA, baseRef string) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetTaskPreparationBase(ctx, gen.SetTaskPreparationBaseParams{
			DiffBaseSha: baseSHA,
			DiffBaseRef: baseRef,
			ID:          id,
		})
		if err != nil {
			return false, fmt.Errorf("record task preparation base for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionProvisionState publishes async Chat progress and commits the
// automation launch marker with readiness, without rewriting controller facts.
func (s *Store) SetSessionProvisionState(
	ctx context.Context,
	id domain.SessionID,
	state domain.SessionProvisionState,
	provisionError string,
	now time.Time,
) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetSessionProvisionState(ctx, gen.SetSessionProvisionStateParams{
			ProvisionState: state.WithDefault(),
			ProvisionError: provisionError,
			UpdatedAt:      now,
			ID:             id,
		})
		if err != nil {
			return false, fmt.Errorf("set provision state for %s: %w", id, err)
		}
		if rows > 0 && state.WithDefault() == domain.SessionProvisionReady {
			if err := q.CommitReadyAutomation(ctx, id); err != nil {
				return false, fmt.Errorf("complete automation launch for %s: %w", id, err)
			}
		}
		return rows > 0, nil
	})
}

// SetSessionProvisionSteps publishes start progress and the pre-launch setup
// checkpoint. Like SetSessionProvisionState it writes only its own column.
func (s *Store) SetSessionProvisionSteps(
	ctx context.Context,
	id domain.SessionID,
	steps []domain.SessionProvisionStep,
	now time.Time,
) error {
	return s.taskWrite(ctx, id, func(ctx context.Context, q *gen.Queries) error {
		raw, err := json.Marshal(steps)
		if err != nil {
			return fmt.Errorf("encode provision steps for %s: %w", id, err)
		}
		if _, err := q.SetSessionProvisionSteps(ctx, gen.SetSessionProvisionStepsParams{
			ProvisionSteps: string(raw),
			UpdatedAt:      now,
			ID:             id,
		}); err != nil {
			return fmt.Errorf("set provision steps for %s: %w", id, err)
		}
		return nil
	})
}

// SetSessionBranchState records the branch-state reconcile's latest facts. It writes
// only its own column, so a stale session read cannot replay other fields.
func (s *Store) SetSessionBranchState(ctx context.Context, id domain.SessionID, state domain.SessionBranchState) (bool, error) {
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		raw, err := json.Marshal(state)
		if err != nil {
			return false, fmt.Errorf("encode branch state for %s: %w", id, err)
		}
		rows, err := q.SetSessionBranchState(ctx, gen.SetSessionBranchStateParams{
			BranchState: string(raw),
			ID:          id,
		})
		if err != nil {
			return false, fmt.Errorf("set branch state for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// PromoteTaskPreparation makes a hidden speculative row visible without
// touching workspace facts that may be published by the preparation goroutine.
func (s *Store) PromoteTaskPreparation(ctx context.Context, id domain.SessionID, rec domain.SessionRecord) (bool, error) {
	return taskExecutionWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		if err := checkLaunchDefaults(ctx, q, rec); err != nil {
			return false, err
		}
		if err := domain.ValidateMaxCost(rec.MaxCostUSD); err != nil {
			return false, err
		}
		if err := rec.TaskType.ValidateAutomation(rec.AutoReviewEnabled, rec.AutoMergeEnabled, rec.AutoInjectCI, rec.AutoInjectReview); err != nil {
			return false, err
		}
		activity := normalActivity(rec.Activity, rec.UpdatedAt)
		rows, err := q.PromoteTaskPreparation(ctx, gen.PromoteTaskPreparationParams{
			TerminateOnPRMerge:  rec.TerminateOnPRMerge,
			UseMemories:         rec.UseMemories,
			TaskType:            string(rec.TaskType.WithDefault()),
			IssueID:             rec.IssueID,
			Kind:                rec.Kind,
			Harness:             rec.Harness,
			AutoReviewEnabled:   rec.AutoReviewEnabled,
			DisplayName:         rec.DisplayName,
			DisplayNameExplicit: rec.DisplayNameExplicit,
			ActivityState:       activity.State,
			ActivityLastAt:      activity.LastActivityAt,
			SessionMode:         domain.NormalizeSessionMode(rec.Mode),
			Model:               rec.Metadata.Model,
			Effort:              rec.Metadata.Effort,
			SessionPermissions:  string(rec.Metadata.Permissions),
			RequestedOutput:     string(rec.RequestedOutput),
			CreatedAt:           rec.CreatedAt,
			UpdatedAt:           rec.UpdatedAt,
			AutoInjectReview:    rec.AutoInjectReview,
			AutoInjectCI:        rec.AutoInjectCI,
			ProvisionState:      rec.ProvisionState.WithDefault(),
			ClientRequestID:     rec.ClientRequestID,
			ClientRequestHash:   rec.ClientRequestHash,
			ID:                  id,
		})
		if err != nil {
			return false, fmt.Errorf("promote task preparation %s: %w", id, err)
		}
		if rows > 0 {
			if err := selectWorkflow(ctx, q, rec, false); err != nil {
				return false, err
			}
			if err := recordLaunchFacts(ctx, q, id, rec); err != nil {
				return false, err
			}
			if err := initialTaskGroup(ctx, q, id, rec); err != nil {
				return false, err
			}
		}
		if rows > 0 && rec.InitialReviewPR != nil {
			if rec.TaskType != domain.TaskPRReview || rec.TaskParentID != "" {
				return false, domain.ErrTaskTypeIneligible
			}
			rec.ID = id
			if rec.ReviewerHarness != "" {
				if _, err := q.SetSessionReviewerConfig(ctx, gen.SetSessionReviewerConfigParams{ID: id, ReviewerHarness: rec.ReviewerHarness, ReviewerAgentConfig: mustMarshalAgentConfig(rec.ReviewerConfig), UpdatedAt: rec.UpdatedAt}); err != nil {
					return false, err
				}
			}
			if err := insertInitialReview(ctx, q, rec); err != nil {
				return false, err
			}
		}
		if rows > 0 && rec.AutoMergeEnabled {
			if err := q.SetTaskAutoMerge(ctx, gen.SetTaskAutoMergeParams{TaskID: string(id), Enabled: true, State: "pending", Reason: "Waiting for tracked PRs and merge guards"}); err != nil {
				return false, err
			}
		}
		if rows > 0 && rec.MaxCostUSD != nil {
			if err := q.InsertTaskCostLimit(ctx, gen.InsertTaskCostLimitParams{TaskID: string(id), MaxCostUsd: sql.NullInt64{Int64: *rec.MaxCostUSD, Valid: true}}); err != nil {
				return false, err
			}
		}
		return rows > 0, nil
	})
}

// DeleteTaskPreparation removes only a row that has not been claimed.
func (s *Store) DeleteTaskPreparation(ctx context.Context, id domain.SessionID) (bool, error) {
	ctx, release, err := s.AcquireTaskMutation(ctx, id)
	if err != nil {
		return false, err
	}
	defer release()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin delete task preparation %s: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := verifyTaskMutation(ctx, s.qw.WithTx(tx), id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
DELETE FROM change_log
WHERE session_id = ?
  AND EXISTS (SELECT 1 FROM sessions WHERE id = ? AND is_task_preparation = 1)`, id, id); err != nil {
		return false, fmt.Errorf("delete task preparation %s change log: %w", id, err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND is_task_preparation = 1`, id)
	if err != nil {
		return false, fmt.Errorf("delete task preparation %s: %w", id, err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete task preparation %s rows affected: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit delete task preparation %s: %w", id, err)
	}
	return rows > 0, nil
}

// UpdateSession writes the general mutable state of an existing session. The
// provisioning state is owned by SetSessionProvisionState so stale lifecycle
// snapshots cannot overwrite asynchronous start progress.
func (s *Store) UpdateSession(ctx context.Context, rec domain.SessionRecord) error {
	ctx, releaseMutation, mutationErr := s.AcquireTaskMutation(ctx, rec.ID)
	if mutationErr != nil {
		return mutationErr
	}
	defer releaseMutation()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "update session", func(q *gen.Queries) error { return updateSessionRow(ctx, q, rec) })
}

// updateSessionRow writes the general session state plus, once, an import's
// adoption. Other import facts change only through SetSessionImportWorkspace.
func updateSessionRow(ctx context.Context, q *gen.Queries, rec domain.SessionRecord) error {
	if err := verifyTaskMutation(ctx, q, rec.ID); err != nil {
		return err
	}
	current, err := q.GetSession(ctx, rec.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrSessionChanged
	}
	if err != nil {
		return err
	}
	if current.Revision != rec.Revision {
		return domain.ErrSessionChanged
	}
	if current.AutomationInvocation != rec.AutomationInvocation || current.Kind != storedSessionKind(rec.Kind) || domain.SessionID(current.TaskParentID.String) != rec.TaskParentID {
		return errors.New("general session updates cannot change task identity or role")
	}
	// For worker roots this flag is a compatibility projection of the durable
	// lifecycle. Only CommitTaskOperation may change it; runtime death is an
	// activity observation, not an archive command.
	if rec.TaskType.WithDefault() != domain.TaskType(current.TaskType).WithDefault() {
		return domain.ErrTaskChanged
	}
	if err := rec.TaskType.ValidateAutomation(rec.AutoReviewEnabled, false, rec.AutoInjectCI, rec.AutoInjectReview); err != nil {
		return err
	}
	if current.TaskLifecycle != "" && !current.TaskParentID.Valid && rec.IsTerminated != current.IsTerminated {
		return domain.ErrTaskChanged
	}
	if current.TaskLifecycle != "" && current.TaskLifecycle != string(domain.TaskOpen) {
		if rec.Activity.State != domain.ActivityExited || rec.Harness != current.Harness ||
			(rec.Metadata.RuntimeLaunchID != "" && rec.Metadata.RuntimeLaunchID != current.RuntimeLaunchID) ||
			(rec.Metadata.ControllerGeneration != "" && rec.Metadata.ControllerGeneration != current.ControllerGeneration) ||
			(rec.Metadata.RuntimeHandleID != "" && rec.Metadata.RuntimeHandleID != current.RuntimeHandleID) ||
			(current.IsTerminated && !rec.IsTerminated) {
			return domain.ErrTaskExecutionClosed
		}
	}
	rows, err := q.UpdateSession(ctx, recordToUpdate(rec))
	if err != nil {
		return err
	}
	if rows != 1 {
		return domain.ErrSessionChanged
	}
	if source := rec.Metadata.ImportSource; source != nil && source.Adopted {
		return q.AdoptSessionImport(ctx, gen.AdoptSessionImportParams{ID: rec.ID, ImportSource: marshalImportSource(source)})
	}
	return nil
}

// SetSessionHibernated changes only the durable sleep marker if the caller's
// session snapshot is still current. Passing nil clears the marker on wake.
func (s *Store) SetSessionHibernated(ctx context.Context, id domain.SessionID, expectedRevision int64, at *time.Time) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetSessionHibernated(ctx, gen.SetSessionHibernatedParams{
			HibernatedAt:     timePtrToNullTime(at),
			ID:               id,
			ExpectedRevision: expectedRevision,
		})
		if err != nil {
			return false, fmt.Errorf("set session hibernation for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionRuntimeReleased records that AO destroys launchID's terminal on
// purpose, keeping the session. It writes nothing unless launchID is still the
// session's current launch. Callers hold an agent-operation lease, so competing
// durable ownership must return a conflict rather than wait for recovery.
func (s *Store) SetSessionRuntimeReleased(ctx context.Context, id domain.SessionID, launchID string) (bool, error) {
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetSessionRuntimeReleased(ctx, gen.SetSessionRuntimeReleasedParams{ID: id, LaunchID: launchID})
		if err != nil {
			return false, fmt.Errorf("set session runtime release for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// UpdateSessionModel changes only the selected model, leaving concurrent
// lifecycle and controller ownership updates intact.
func (s *Store) UpdateSessionModel(ctx context.Context, id domain.SessionID, model string) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.UpdateSessionModel(ctx, gen.UpdateSessionModelParams{
			ID:    id,
			Model: model,
		})
		if err != nil {
			return false, fmt.Errorf("update session model for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// UpdateSessionArtifactOutput changes only artifact_dir and
// session_output_type, leaving concurrent lifecycle/controller/activity
// writes intact. lifecycle.Manager.ReconcileSessionOutputType uses this
// instead of a read-modify-write UpdateSession so a stale in-memory
// SessionRecord read before a concurrent termination (or other update) can
// never replay is_terminated, activity, runtime identity, or preview state
// backwards over that newer write. A durable owner returns a retryable conflict
// instead of blocking the shared observer or an API read-repair lock.
func (s *Store) UpdateSessionArtifactOutput(ctx context.Context, id domain.SessionID, artifactDir string, outputType domain.SessionOutputType) (bool, error) {
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.UpdateSessionArtifactOutput(ctx, gen.UpdateSessionArtifactOutputParams{
			ID:                id,
			ArtifactDir:       artifactDir,
			SessionOutputType: string(outputType),
		})
		if err != nil {
			return false, fmt.Errorf("update session artifact output for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// UpdateBrowserCapabilityVerifier rotates only the verifier when the caller's
// controller-owner snapshot is still current. It deliberately leaves every
// other mutable session field, including user-visible recency, untouched.
func (s *Store) UpdateBrowserCapabilityVerifier(
	ctx context.Context,
	id domain.SessionID,
	expected domain.SessionControllerOwner,
	verifier string,
) (bool, error) {
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.UpdateBrowserCapabilityVerifier(ctx, gen.UpdateBrowserCapabilityVerifierParams{
			BrowserCapabilityVerifier:      verifier,
			ID:                             id,
			ExpectedHarness:                expected.Harness,
			ExpectedSessionMode:            domain.NormalizeSessionMode(expected.Mode),
			ExpectedIsTerminated:           expected.IsTerminated,
			ExpectedRuntimeLaunchID:        expected.RuntimeLaunchID,
			ExpectedAgentSessionID:         expected.AgentSessionID,
			ExpectedAgentSessionIDLaunchID: expected.AgentSessionIDLaunchID,
			ExpectedProviderConversationID: expected.ProviderConversationID,
			ExpectedControllerGeneration:   expected.ControllerGeneration,
		})
		if err != nil {
			return false, fmt.Errorf("update browser capability verifier for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// UpdateSessionFromActivitySignal projects activity-derived session metadata
// only when the signal still belongs to the session's active harness launch.
func (s *Store) UpdateSessionFromActivitySignal(
	ctx context.Context,
	rec domain.SessionRecord,
	expectedRevision int64,
) (bool, error) {
	return s.updateSessionFromActivitySignal(ctx, rec.ID, activitySignalProjectionParams(rec, expectedRevision))
}

// UpdateSessionFromActivitySignalAndAcceptSemanticDelivery is
// UpdateSessionFromActivitySignal that also records deliveryID as accepted by
// the session's runtime launch. It is one fenced write, so acceptance lands
// only with a projection that still owns that launch.
func (s *Store) UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(
	ctx context.Context,
	rec domain.SessionRecord,
	expectedRevision int64,
	deliveryID string,
) (bool, error) {
	if deliveryID == "" || strings.ContainsRune(deliveryID, ' ') {
		return false, fmt.Errorf("semantic delivery id %q is invalid", deliveryID)
	}
	params := activitySignalProjectionParams(rec, expectedRevision)
	params.AcceptedDeliveryID = deliveryID
	return s.updateSessionFromActivitySignal(ctx, rec.ID, params)
}

func (s *Store) updateSessionFromActivitySignal(ctx context.Context, id domain.SessionID, params gen.UpdateSessionFromActivitySignalParams) (bool, error) {
	ctx, releaseMutation, mutationErr := s.AcquireTaskObservation(ctx, id, params.ExpectedRuntimeLaunchID, params.ExpectedControllerGeneration)
	if errors.Is(mutationErr, domain.ErrSessionChanged) || errors.Is(mutationErr, domain.ErrTaskExecutionClosed) {
		return false, nil
	}
	if mutationErr != nil {
		return false, mutationErr
	}
	defer releaseMutation()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var rows int64
	err := s.inTx(ctx, "project task activity", func(q *gen.Queries) error {
		if err := requireTaskObservation(ctx, q, id); err != nil {
			return err
		}
		var err error
		rows, err = q.UpdateSessionFromActivitySignal(ctx, params)
		if err == nil && rows > 0 {
			err = acceptNativeOutgoing(ctx, q, id, params.ExpectedRuntimeLaunchID, params.AcceptedDeliveryID, params.UpdatedAt)
		}
		return err
	})
	if errors.Is(err, domain.ErrTaskExecutionClosed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("update session %s from activity signal: %w", id, err)
	}
	return rows > 0, nil
}

// SemanticDeliveryAccepted reports whether runtimeLaunchID of session id
// accepted deliveryID, even if later prompts replaced the conversation
// checkpoint.
func (s *Store) SemanticDeliveryAccepted(ctx context.Context, id domain.SessionID, runtimeLaunchID, deliveryID string) (bool, error) {
	if runtimeLaunchID == "" || deliveryID == "" || strings.ContainsRune(deliveryID, ' ') {
		return false, nil
	}
	if requestID, ok := domain.CoordinationWorkID(deliveryID); ok {
		work, found, err := s.GetCoordinationWork(ctx, requestID)
		return found && work.TargetSessionID == id && work.TargetLaunchID == runtimeLaunchID && work.AcceptedAt != nil, err
	}
	if requestID, ok := domain.CoordinationWakeID(deliveryID); ok {
		work, found, err := s.GetCoordinationWork(ctx, requestID)
		return found && work.CallerSessionID == id && work.WakeState == "accepted", err
	}
	accepted, err := s.qr.SessionAcceptedDelivery(ctx, gen.SessionAcceptedDeliveryParams{
		ID: id, DeliveryID: deliveryID, RuntimeLaunchID: runtimeLaunchID,
	})
	if err != nil {
		return false, fmt.Errorf("read accepted delivery %s for session %s: %w", deliveryID, id, err)
	}
	return accepted, nil
}

func activitySignalProjectionParams(rec domain.SessionRecord, expectedRevision int64) gen.UpdateSessionFromActivitySignalParams {
	activity := normalActivity(rec.Activity, rec.UpdatedAt)
	return gen.UpdateSessionFromActivitySignalParams{
		ActivityState:                    activity.State,
		ActivityLastAt:                   activity.LastActivityAt,
		FirstSignalAt:                    timeToNullTime(rec.FirstSignalAt),
		AgentSessionID:                   rec.Metadata.AgentSessionID,
		AgentSessionIDLaunchID:           rec.Metadata.AgentSessionIDLaunchID,
		NativeIdentityObservedAt:         timeToNullTime(rec.Metadata.NativeIdentityObservedAt),
		LatestUserPrompt:                 rec.Metadata.LatestUserPrompt,
		LatestUserPromptAt:               timeToNullTime(rec.Metadata.LatestUserPromptAt),
		LatestAssistantUpdate:            rec.Metadata.LatestAssistantUpdate,
		LatestAssistantUpdateAt:          timeToNullTime(rec.Metadata.LatestAssistantUpdateAt),
		ConversationCheckpointState:      normalizedConversationCheckpointState(rec.Metadata),
		ConversationCheckpointGeneration: rec.Metadata.ConversationCheckpointGeneration,
		ConversationCheckpointNativeID:   rec.Metadata.ConversationCheckpointNativeID,
		ConversationCheckpointTurnID:     rec.Metadata.ConversationCheckpointTurnID,
		NativeCheckpointEvidence:         rec.Metadata.NativeCheckpointEvidence,
		ConversationCheckpointUnsettled:  rec.Metadata.ConversationCheckpointUnsettled,
		NativeTranscriptPath:             rec.Metadata.NativeTranscriptPath,
		ClaudeActivityFacts:              rec.Metadata.ClaudeActivityFacts,
		CodexActivityFacts:               rec.Metadata.CodexActivityFacts,
		UpdatedAt:                        rec.UpdatedAt,
		ID:                               rec.ID,
		ExpectedRevision:                 expectedRevision,
		ExpectedHarness:                  rec.Harness,
		ExpectedSessionMode:              domain.NormalizeSessionMode(rec.Mode),
		ExpectedRuntimeLaunchID:          rec.Metadata.RuntimeLaunchID,
		ExpectedControllerGeneration:     rec.Metadata.ControllerGeneration,
	}
}

// RecordSessionLatestUserPrompt persists pane-delivered user direction without
// rewriting lifecycle ownership. Because the provider hook may be lost, the
// same atomic write clears any prior assistant pairing and trusted checkpoint
// provenance. An unresolved Stop boundary remains until a canonical main-turn
// hook supplies the missing boundary evidence.
func (s *Store) RecordSessionLatestUserPrompt(ctx context.Context, id domain.SessionID, prompt string, updatedAt time.Time) (bool, error) {
	return taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.RecordSessionLatestUserPrompt(ctx, gen.RecordSessionLatestUserPromptParams{
			LatestUserPrompt: prompt,
			UpdatedAt:        timeToNullTime(updatedAt),
			ID:               id,
		})
		if err != nil {
			return false, fmt.Errorf("record latest user prompt for session %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// ClaimChatControllerGeneration makes generation the only Chat controller that
// may project provider events for this session. The narrow update avoids writing
// a stale full SessionRecord over lifecycle facts changed by another goroutine.
func (s *Store) ClaimChatControllerGeneration(
	ctx context.Context,
	id domain.SessionID,
	generation string,
) error {
	ctx, release, err := s.acquireTaskPhysical(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "claim task controller", func(q *gen.Queries) error {
		if err := requireTaskExecution(ctx, q, id); err != nil {
			return err
		}
		rows, err := q.ClaimChatControllerGeneration(ctx, gen.ClaimChatControllerGenerationParams{
			ControllerGeneration: generation,
			ID:                   id,
		})
		if err != nil {
			return fmt.Errorf("claim chat controller generation for %s: %w", id, err)
		}
		if rows == 0 {
			return fmt.Errorf("claim chat controller generation for %s: chat session not found", id)
		}
		return nil
	})
}

// RenameSession updates only the user-facing display name for an existing
// session. It returns ok=false when the session id does not exist. The
// sessions_cdc_update trigger fans out a session_updated CDC event when the
// display name actually changes.
func (s *Store) RenameSession(ctx context.Context, id domain.SessionID, displayName string, updatedAt time.Time) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.RenameSession(ctx, gen.RenameSessionParams{
			ID:          id,
			DisplayName: displayName,
			UpdatedAt:   updatedAt,
		})
		if err != nil {
			return false, fmt.Errorf("rename session %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// RenameSessionIfDisplayName applies a generated title only while the session
// still carries AO's provisional name, so a concurrent human rename wins.
func (s *Store) RenameSessionIfDisplayName(
	ctx context.Context,
	id domain.SessionID,
	currentDisplayName, displayName string,
	updatedAt time.Time,
) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.RenameSessionIfDisplayName(ctx, gen.RenameSessionIfDisplayNameParams{
			ID:                 id,
			CurrentDisplayName: currentDisplayName,
			DisplayName:        displayName,
			UpdatedAt:          updatedAt,
		})
		if err != nil {
			return false, fmt.Errorf("rename session %s if unchanged: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionPinned updates the pinned status of a session.
func (s *Store) SetSessionPinned(ctx context.Context, id domain.SessionID, isPinned bool, pinnedAt *time.Time, updatedAt time.Time) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetSessionPinned(ctx, gen.SetSessionPinnedParams{
			ID:        id,
			IsPinned:  isPinned,
			PinnedAt:  timePtrToNullTime(pinnedAt),
			UpdatedAt: updatedAt,
		})
		if err != nil {
			return false, fmt.Errorf("set session pinned %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionTerminateOnPRMerge updates the user's merge-completion lifecycle
// policy. It returns ok=false when the session id does not exist.
func (s *Store) SetSessionTerminateOnPRMerge(ctx context.Context, id domain.SessionID, terminate bool, updatedAt time.Time) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		rows, err := q.SetSessionTerminateOnPRMerge(ctx, gen.SetSessionTerminateOnPRMergeParams{
			ID:                 id,
			TerminateOnPRMerge: terminate,
			UpdatedAt:          updatedAt,
		})
		if err != nil {
			return false, fmt.Errorf("set terminate-on-pr-merge for session %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionAutoInjectReview persists a session's automatic review-injection policy.
func (s *Store) SetSessionAutoInjectReview(ctx context.Context, id domain.SessionID, autoInject bool, updatedAt time.Time) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		if autoInject {
			if err := validateSessionAutomation(ctx, q, id, false, false, true); err != nil {
				return false, err
			}
		}
		rows, err := q.SetSessionAutoInjectReview(ctx, gen.SetSessionAutoInjectReviewParams{
			ID:               id,
			AutoInjectReview: autoInject,
			UpdatedAt:        updatedAt,
		})
		if err != nil {
			return false, fmt.Errorf("set auto-inject review for session %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// SetSessionAutoInjectCI persists the CI-failure injection policy for the
// session and every PR currently owned by it. Future PRs still inherit this
// value from the session row when first observed.
func (s *Store) SetSessionAutoInjectCI(ctx context.Context, id domain.SessionID, autoInject bool, updatedAt time.Time) (bool, error) {
	ctx, releaseMutation, mutationErr := s.AcquireTaskMutation(ctx, id)
	if mutationErr != nil {
		return false, mutationErr
	}
	defer releaseMutation()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var updated bool
	err := s.inTx(ctx, fmt.Sprintf("set auto-inject CI for session %s", id), func(q *gen.Queries) error {
		if err := verifyTaskMutation(ctx, q, id); err != nil {
			return err
		}
		if autoInject {
			if err := validateSessionAutomation(ctx, q, id, false, true, false); err != nil {
				return err
			}
		}
		rows, err := q.SetSessionAutoInjectCI(ctx, gen.SetSessionAutoInjectCIParams{
			ID:           id,
			AutoInjectCI: autoInject,
			UpdatedAt:    updatedAt,
		})
		if err != nil {
			return err
		}
		if rows == 0 {
			return nil
		}
		updated = true
		if err := q.SetPRAutoInjectCIBySession(ctx, gen.SetPRAutoInjectCIBySessionParams{
			AutoInjectCI: autoInject,
			SessionID:    id,
		}); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return updated, nil
}

// SetSessionReviewerConfig persists the reviewer preference for one session.
func (s *Store) SetSessionReviewerConfig(
	ctx context.Context,
	id domain.SessionID,
	harness domain.ReviewerHarness,
	config domain.AgentConfig,
	updatedAt time.Time,
) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		// Both primary-only setters change the effective roster. Check the
		// reservation in the same transaction that would change inheritance.
		runs, err := q.ListRunningReviewRunsBySession(ctx, id)
		if err != nil {
			return false, err
		}
		for _, run := range runs {
			if reviewRunFromRow(run).ReservesReviewerSettings() {
				return false, domain.ErrWorkflowReviewRunning
			}
		}
		encoded, err := marshalAgentConfig(config)
		if err != nil {
			return false, fmt.Errorf("set reviewer config for %s: %w", id, err)
		}
		rows, err := q.SetSessionReviewerConfig(ctx, gen.SetSessionReviewerConfigParams{
			ReviewerHarness:     harness,
			ReviewerAgentConfig: encoded,
			UpdatedAt:           updatedAt,
			ID:                  id,
		})
		if err != nil {
			return false, fmt.Errorf("set reviewer config for %s: %w", id, err)
		}
		if rows > 0 {
			// Both public primary setters use this transaction. Keep supporting
			// choices but let the primary follow the saved session preference.
			if err := q.UseSessionPrimaryReviewerSettings(ctx, string(id)); err != nil {
				return false, err
			}
		}
		return rows > 0, nil
	})
}

// SetSessionAutoReview persists the daemon-side review automation toggle.
func (s *Store) SetSessionAutoReview(ctx context.Context, id domain.SessionID, enabled bool, updatedAt time.Time) (bool, error) {
	return taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (bool, error) {
		if enabled {
			if err := validateSessionAutomation(ctx, q, id, true, false, false); err != nil {
				return false, err
			}
		}
		rows, err := q.SetSessionAutoReview(ctx, gen.SetSessionAutoReviewParams{
			AutoReviewEnabled: enabled,
			UpdatedAt:         updatedAt,
			ID:                id,
		})
		if err != nil {
			return false, fmt.Errorf("set auto review for %s: %w", id, err)
		}
		return rows > 0, nil
	})
}

// DeleteSession removes a session row, but only if it is still in seed state
// (no workspace, no runtime handle, no agent session id, no prompt, no handoff
// metadata, and not already terminated). Rows that have observable spawn output are immutable
// to preserve the no-resurrection guarantee — for those, callers fall back to
// MarkTerminated (lifecycle.Manager) instead.
//
// The deletion runs in a transaction. It first probes seed state with
// SessionIsSeed; only if that returns true does it clear the session's
// change_log rows (required because change_log FKs sessions(id) without
// ON DELETE CASCADE) and then delete the session row. For live or absent
// sessions the transaction commits with no rows touched — critically, the
// session_created / session_updated CDC events for live sessions are NOT
// destroyed when callers (e.g. RollbackSpawn's delete-then-kill fallback)
// invoke DeleteSession on a fully-spawned row.
//
// Returns deleted=true when a seed row was removed; deleted=false when the
// session id did not match a seed row (either it never existed, or it had
// already progressed past seed state). The latter case is benign — the caller
// should fall back to MarkTerminated.
func (s *Store) DeleteSession(ctx context.Context, id domain.SessionID) (bool, error) {
	ctx, release, err := s.AcquireTaskMutation(ctx, id)
	if err != nil {
		return false, err
	}
	defer release()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin delete seed session: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := verifyTaskMutation(ctx, s.qw.WithTx(tx), id); err != nil {
		return false, err
	}
	q := s.qw.WithTx(tx)

	isSeed, err := q.SessionIsSeed(ctx, id)
	if err != nil {
		return false, fmt.Errorf("delete seed session: probe seed state for %s: %w", id, err)
	}
	if !isSeed {
		// Commit the empty tx so we don't leak a transaction. Critically, do
		// NOT touch change_log here — for a live session that contains real
		// session_created / session_updated CDC events.
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("delete seed session: commit no-op: %w", err)
		}
		return false, nil
	}

	if err := protectGroupHistory(ctx, q, id); err != nil {
		return false, err
	}
	// Every manual membership edit clears the seed marker, even a move back
	// to the same group. Only undo the assignment still owned by this seed.
	seed := groupColumn(string(id))
	sources, err := q.RelatedTaskJoins(ctx, seed)
	if err != nil {
		return false, err
	}
	for _, source := range sources {
		// The source can accrue charges while the seed is provisioning.
		// Apply the same protection as an explicit membership change.
		if err := protectGroupHistory(ctx, q, domain.SessionID(source)); errors.Is(err, domain.ErrTaskGroupBudget) {
			continue
		} else if err != nil {
			return false, err
		}
		if err := q.RollbackRelatedTaskJoin(ctx, gen.RollbackRelatedTaskJoinParams{JoinedBySeed: seed, TaskID: source}); err != nil {
			return false, fmt.Errorf("rollback related task join for %s: %w", id, err)
		}
	}

	// Drop change_log rows for this session id first so the FK doesn't reject
	// the session DELETE. We do not touch project-level events (session_id IS
	// NULL) — those belong to the project, not this session. Both this DELETE
	// and the session DELETE below run via raw ExecContext to sidestep sqlc
	// 1.31's SQLite-parser bug, which strips trailing `?` placeholders and
	// string literals from DELETE statements (see queries/changelog.sql and
	// queries/sessions.sql for the documented workaround context).
	if _, err := tx.ExecContext(ctx, `DELETE FROM change_log WHERE session_id = ?`, id); err != nil {
		return false, fmt.Errorf("delete seed session: clear change log for %s: %w", id, err)
	}
	res, err := tx.ExecContext(ctx, `
DELETE FROM sessions
WHERE id = ?
  AND is_terminated = 0
  AND workspace_path = ''
  AND runtime_handle_id = ''
  AND agent_session_id = ''
  AND prompt = ''
  AND latest_user_prompt = ''
  AND latest_user_prompt_at IS NULL
  AND latest_assistant_update = ''
  AND native_transcript_path = ''`, id)
	if err != nil {
		return false, fmt.Errorf("delete seed session %s: %w", id, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete seed session %s: rows affected: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("delete seed session: commit: %w", err)
	}
	return n > 0, nil
}

// standaloneSessionIDPrefix is the id prefix of sessions with no project.
const standaloneSessionIDPrefix = "standalone"

const sessionDeleteBatch = 1000

var sessionDeleteDrains = []string{
	`DELETE FROM conversation_provider_events WHERE id IN (
    SELECT id FROM conversation_provider_events WHERE session_id = ?1 LIMIT ?2
) AND EXISTS (SELECT 1 FROM sessions WHERE id = ?1 AND is_terminated = 1)`,
	`DELETE FROM conversation_activities WHERE id IN (
    SELECT a.id FROM conversation_activities a
    JOIN conversations c ON c.id = a.conversation_id
    WHERE c.session_id = ?1 LIMIT ?2
) AND EXISTS (SELECT 1 FROM sessions WHERE id = ?1 AND is_terminated = 1)`,
}

// DeleteTerminatedSession removes a terminated session's row; its own
// conversations, cleanup facts, PR facts and the other per-session rows go with
// it through ON DELETE CASCADE. Callers decide whether the session's workspace
// is released first; this only refuses live sessions and, with
// domain.ErrSessionHistoryShared, shared conversation history. The final
// transaction checks both again, so a concurrent restore cannot slip between
// the checks and the delete.
//
// The session's number is recorded in session_num_floors so the next spawn
// never reuses its id (or its branch name). Its usage events cascade away with
// their usage_bindings, so their spend is first folded into
// deleted_session_account_usage, which keeps it in the agent account usage
// view. Its change_log rows are dropped
// because change_log references sessions without ON DELETE CASCADE; the
// sessions_cdc_delete trigger adds one project-level session_updated event in
// their place so every client refetches the list the session left.
//
// Returns deleted=false when id does not name a terminated session.
func (s *Store) DeleteTerminatedSession(ctx context.Context, id domain.SessionID) (bool, error) {
	ctx, release, err := s.TryAcquireTaskMutation(ctx, id)
	if err != nil {
		return false, err
	}
	defer release()
	if _, _, ok, err := deletableTerminatedSession(ctx, s.readDB, id); err != nil || !ok {
		return false, err
	}
	if err := protectGroupHistory(ctx, s.qr, id); err != nil {
		return false, err
	}
	// The drains commit independently. Check the same ownership rule as
	// the final delete trigger before dropping any conversation history.
	if owned, err := s.qr.AutomationOwnsSession(ctx, id); err != nil {
		return false, err
	} else if owned {
		return false, fmt.Errorf("automation still owns this session: %w", domain.ErrSessionChanged)
	}
	for _, query := range sessionDeleteDrains {
		if err := s.drainSessionRows(ctx, query, id); err != nil {
			return false, fmt.Errorf("delete session %s: clear history: %w", id, err)
		}
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.writeDB.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("delete session %s: begin: %w", id, err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := verifyTaskMutation(ctx, s.qw.WithTx(tx), id); err != nil {
		return false, err
	}
	projectID, num, ok, err := deletableTerminatedSession(ctx, tx, id)
	if err != nil || !ok {
		return false, err
	}
	if err := protectGroupHistory(ctx, s.qw.WithTx(tx), id); err != nil {
		return false, err
	}
	if err := s.prepareTaskAgentDeletion(ctx, tx, id); err != nil {
		return false, err
	}
	prefix := standaloneSessionIDPrefix
	if projectID.Valid && projectID.String != "" {
		prefix = projectID.String
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO session_num_floors (id_prefix, max_num) VALUES (?, ?)
ON CONFLICT (id_prefix) DO UPDATE SET max_num = MAX(max_num, excluded.max_num)`, prefix, num); err != nil {
		return false, fmt.Errorf("delete session %s: record number floor: %w", id, err)
	}
	if err := foldDeletedSessionAccountUsage(ctx, s.qw.WithTx(tx), id); err != nil {
		return false, fmt.Errorf("delete session %s: keep account usage: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE conversation_branches
SET parent_branch_id = NULL, fork_after_turn_id = NULL, replaced_turn_id = NULL
WHERE conversation_id IN (SELECT id FROM conversations WHERE session_id = ?1)
  AND (parent_branch_id IS NOT NULL OR fork_after_turn_id IS NOT NULL OR replaced_turn_id IS NOT NULL)`, id); err != nil {
		return false, fmt.Errorf("delete session %s: unlink branches: %w", id, err)
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE conversation_turns SET retry_of_turn_id = NULL
WHERE conversation_id IN (SELECT id FROM conversations WHERE session_id = ?1)
  AND retry_of_turn_id IS NOT NULL`, id); err != nil {
		return false, fmt.Errorf("delete session %s: unlink retries: %w", id, err)
	}
	if err := s.qw.WithTx(tx).SettleDeletedAutomationLaunch(ctx, gen.SettleDeletedAutomationLaunchParams{
		SessionID: id, Now: sql.NullTime{Time: time.Now().UTC(), Valid: true},
	}); err != nil {
		return false, fmt.Errorf("delete session %s: settle automation launch: %w", id, err)
	}
	// Raw ExecContext for the same sqlc DELETE-parsing reason as DeleteSession.
	if _, err := tx.ExecContext(ctx, `DELETE FROM change_log WHERE session_id = ?`, id); err != nil {
		return false, fmt.Errorf("delete session %s: clear change log: %w", id, err)
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND is_terminated = 1`, id)
	if err != nil {
		return false, fmt.Errorf("delete session %s: %w", id, err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return false, fmt.Errorf("delete session %s: rows affected: %w", id, err)
	} else if n == 0 {
		return false, nil
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("delete session %s: commit: %w", id, err)
	}
	return true, nil
}

type rowQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func deletableTerminatedSession(ctx context.Context, q rowQueryer, id domain.SessionID) (sql.NullString, int64, bool, error) {
	var projectID sql.NullString
	var num int64
	err := q.QueryRowContext(ctx, `SELECT project_id, num FROM sessions WHERE id = ? AND is_terminated = 1`, id).Scan(&projectID, &num)
	if errors.Is(err, sql.ErrNoRows) {
		return projectID, 0, false, nil
	}
	if err != nil {
		return projectID, 0, false, fmt.Errorf("delete session %s: read: %w", id, err)
	}
	var pendingAgents bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sessions WHERE task_parent_id=?1 AND (task_agent_stop_pending=1 OR (is_terminated=0 AND (activity_state<>'exited' OR (task_agent_archived=0 AND NOT EXISTS(SELECT 1 FROM task_workflows WHERE task_id=?1 AND lifecycle='archived'))))))`, id).Scan(&pendingAgents); err != nil {
		return projectID, 0, false, err
	}
	if pendingAgents {
		return projectID, 0, false, domain.ErrTaskAgentStopPending
	}
	var shared bool
	if err := q.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM conversation_turns t
    JOIN conversations c ON c.id = t.conversation_id
    WHERE t.handled_by_session_id = ?1
      AND (c.session_id IS NULL OR c.session_id <> ?1)
) OR EXISTS (
    SELECT 1 FROM conversations
    WHERE current_session_id = ?1
      AND (session_id IS NULL OR session_id <> ?1)
)`, id).Scan(&shared); err != nil {
		return projectID, 0, false, fmt.Errorf("delete session %s: check shared history: %w", id, err)
	}
	if shared {
		return projectID, 0, false, fmt.Errorf("delete session %s: %w", id, domain.ErrSessionHistoryShared)
	}
	return projectID, num, true, nil
}

func (s *Store) drainSessionRows(ctx context.Context, query string, id domain.SessionID) error {
	for {
		if err := s.writeMu.LockContext(ctx); err != nil {
			return err
		}
		var n int64
		err := func() error {
			defer s.writeMu.Unlock()
			tx, err := s.writeDB.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback() }()
			if err := verifyTaskMutation(ctx, s.qw.WithTx(tx), id); err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, query, id, sessionDeleteBatch)
			if err != nil {
				return err
			}
			n, err = res.RowsAffected()
			if err != nil {
				return err
			}
			return tx.Commit()
		}()
		if err != nil || n < sessionDeleteBatch {
			return err
		}
	}
}

// Clearing a preference restores the launch choice. Auto Review enabled
// later follows the current project config without saving an override.
func inheritedQueueReviewer(settings domain.WorkQueueSettings, enabled bool, harness domain.AgentHarness, project domain.ProjectConfig) domain.ReviewerConfig {
	if settings.AutoReview {
		return settings.Reviewer
	}
	if enabled {
		return project.ResolveReviewer(harness)
	}
	return domain.ReviewerConfig{}
}

// ListInheritedQueueReviewers resolves defaults for a page of queue leads
// without reading each lead's full queue state and relations.
func (s *Store) ListInheritedQueueReviewers(ctx context.Context, ids []domain.SessionID) (map[domain.SessionID]domain.ReviewerConfig, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.qr.ListInheritedQueueReviewers(ctx, string(encoded))
	if err != nil {
		return nil, err
	}
	out := make(map[domain.SessionID]domain.ReviewerConfig, len(rows))
	for _, row := range rows {
		var settings domain.WorkQueueSettings
		if err := json.Unmarshal([]byte(row.SettingsJson), &settings); err != nil {
			return nil, fmt.Errorf("decode queue settings for %s: %w", row.ID, err)
		}
		out[row.ID] = inheritedQueueReviewer(settings, row.AutoReviewEnabled, row.Harness, unmarshalProjectConfig(row.Config))
	}
	return out, nil
}

// GetSession returns the full record for a session, or ok=false if absent.
func (s *Store) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	row, err := s.preparedReads.GetSession(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SessionRecord{}, false, nil
	}
	if err != nil {
		return domain.SessionRecord{}, false, fmt.Errorf("get session %s: %w", id, err)
	}
	rec := getSessionRowToRecord(row)
	if rec.TaskParentID != "" || strings.HasPrefix(rec.ClientRequestID, "work:queue-lead-") {
		item, found, err := s.WorkQueueItemForSession(ctx, rec.ID)
		if err != nil {
			return domain.SessionRecord{}, false, err
		}
		if found {
			rec.WorkQueueOwned = true
			if rec.TaskParentID == "" && rec.ReviewerHarness == "" {
				var config domain.ProjectConfig
				if !item.Settings.AutoReview && rec.AutoReviewEnabled {
					project, ok, err := s.GetProject(ctx, string(rec.ProjectID))
					if err != nil {
						return domain.SessionRecord{}, false, err
					}
					if !ok {
						return domain.SessionRecord{}, false, sql.ErrNoRows
					}
					config = project.Config
				}
				rec.WorkQueueInheritedReviewer = inheritedQueueReviewer(item.Settings, rec.AutoReviewEnabled, rec.Harness, config)
			}
			rec.WorkQueueCancelled = item.CancelRequested && item.State == "completed" && item.Phase == "completed" &&
				item.Outcome == "cancelled" && item.LeadSessionID == rec.ID
			queue, _, err := s.GetWorkQueue(ctx, item.ProjectID)
			if err != nil {
				return domain.SessionRecord{}, false, err
			}
			resumable := item.State == "in_progress" || item.Outcome == "completed" && item.Settings.AutoMerge
			rec.WorkQueueHeld = item.CancelRequested || resumable && !queue.Running
			if resumable && !rec.WorkQueueHeld {
				pause, paused, err := s.GetWorkQueuePause(ctx, item.ID)
				if err != nil {
					return domain.SessionRecord{}, false, err
				}
				// Start records intent. Ordinary input/restarts stay fenced until
				// queue restoration invalidates the retained shutdown proof.
				rec.WorkQueueHeld = paused && pause.Stopped
			}
		}
	}
	return rec, true, nil
}

// GetSessionByAutomationRunID returns the unique session spawned for a durable
// automation occurrence, if one exists.
func (s *Store) GetSessionByAutomationRunID(ctx context.Context, id domain.AutomationRunID) (domain.SessionRecord, bool, error) {
	row, err := s.qr.GetSessionByAutomationRunID(ctx, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.SessionRecord{}, false, nil
	}
	if err != nil {
		return domain.SessionRecord{}, false, fmt.Errorf("get automation session %s: %w", id, err)
	}
	return rowToRecord(gen.GetSessionRow(row)), true, nil
}

// ListSessions returns every session in a project, ordered by num.
func (s *Store) ListSessions(ctx context.Context, project domain.ProjectID) ([]domain.SessionRecord, error) {
	rows, err := s.qr.ListSessionsByProject(ctx, optionalProjectID(project))
	if err != nil {
		return nil, fmt.Errorf("list sessions for %s: %w", project, err)
	}
	return mapListSessionsByProjectRows(rows), nil
}

// ListTaskAgentSessions lists one task's children in session order, including archived agents.
func (s *Store) ListTaskAgentSessions(ctx context.Context, parent domain.SessionID) ([]domain.SessionRecord, error) {
	rows, err := s.qr.ListTaskAgentSessions(ctx, sql.NullString{String: string(parent), Valid: parent != ""})
	if err != nil {
		return nil, fmt.Errorf("list task agents for %s: %w", parent, err)
	}
	out := make([]domain.SessionRecord, 0, len(rows))
	for _, row := range rows {
		out = append(out, rowToRecord(gen.GetSessionRow(row)))
	}
	return out, nil
}

// ListAllSessions returns every session across all projects.
func (s *Store) ListAllSessions(ctx context.Context) ([]domain.SessionRecord, error) {
	rows, err := s.qr.ListAllSessions(ctx, true)
	if err != nil {
		return nil, fmt.Errorf("list all sessions: %w", err)
	}
	return mapListAllSessionsRows(rows), nil
}

// ListNonTerminatedSessions filters terminated rows before decoding sessions.
// Exited sessions remain eligible for observation until explicitly terminated.
func (s *Store) ListNonTerminatedSessions(ctx context.Context) ([]domain.SessionRecord, error) {
	rows, err := s.preparedReads.ListAllSessions(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("list non-terminated sessions: %w", err)
	}
	return mapListAllSessionsRows(rows), nil
}

// ListRuntimeObserverSessions returns only the facts used to probe runtimes
// and reconcile terminal activity. These partial records are read-only.
func (s *Store) ListRuntimeObserverSessions(ctx context.Context) ([]domain.SessionRecord, error) {
	rows, err := s.preparedReads.ListRuntimeObserverSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list runtime observer sessions: %w", err)
	}
	out := make([]domain.SessionRecord, len(rows))
	for i, row := range rows {
		out[i] = domain.SessionRecord{
			ID: row.ID, Harness: row.Harness, Mode: domain.NormalizeSessionMode(row.SessionMode),
			Revision: row.Revision,
			Activity: domain.Activity{State: row.ActivityState, LastActivityAt: row.ActivityLastAt},
			Metadata: domain.SessionMetadata{
				RuntimeHandleID: row.RuntimeHandleID, RuntimeLaunchID: row.RuntimeLaunchID,
				RuntimeReleasedLaunchID: row.RuntimeReleasedLaunchID,
			},
		}
	}
	return out, nil
}

// ListChatHibernationCandidates avoids decoding inactive sessions and activity JSON.
func (s *Store) ListChatHibernationCandidates(ctx context.Context) ([]domain.SessionID, error) {
	ids, err := s.qr.ListChatHibernationCandidates(ctx)
	if err != nil {
		return nil, fmt.Errorf("list chat hibernation candidates: %w", err)
	}
	return ids, nil
}

// ListReleasedArchivedSessions returns the archived sessions retention may
// delete, each with when it was archived.
func (s *Store) ListReleasedArchivedSessions(ctx context.Context) ([]domain.ArchivedSession, error) {
	rows, err := s.qr.ListReleasedArchivedSessions(ctx)
	if err != nil {
		return nil, fmt.Errorf("list released archived sessions: %w", err)
	}
	out := make([]domain.ArchivedSession, 0, len(rows))
	for _, row := range rows {
		archivedAt := row.UpdatedAt
		if row.TerminatedAt.Valid {
			archivedAt = row.TerminatedAt.Time
		}
		out = append(out, domain.ArchivedSession{ID: row.ID, ArchivedAt: archivedAt})
	}
	return out, nil
}

// ListTurnFailureCandidates returns the harness's live terminal sessions that
// are in a turn and have a native transcript path, reading only the columns
// the failed-turn observer needs.
func (s *Store) ListTurnFailureCandidates(ctx context.Context, harness domain.AgentHarness) ([]domain.TurnFailureCandidate, error) {
	rows, err := s.qr.ListTurnFailureCandidates(ctx, harness)
	if err != nil {
		return nil, fmt.Errorf("list turn failure candidates: %w", err)
	}
	out := make([]domain.TurnFailureCandidate, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.TurnFailureCandidate{
			ID:                   r.ID,
			Harness:              r.Harness,
			Activity:             domain.Activity{State: r.ActivityState, LastActivityAt: r.ActivityLastAt},
			LatestUserPromptAt:   nullTimeToTime(r.LatestUserPromptAt),
			Revision:             r.Revision,
			RuntimeLaunchID:      r.RuntimeLaunchID,
			NativeTranscriptPath: r.NativeTranscriptPath,
		})
	}
	return out, nil
}

func mapListSessionsByProjectRows(rows []gen.ListSessionsByProjectRow) []domain.SessionRecord {
	out := make([]domain.SessionRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, listSessionsByProjectRowToRecord(r))
	}
	return out
}

func mapListAllSessionsRows(rows []gen.ListAllSessionsRow) []domain.SessionRecord {
	out := make([]domain.SessionRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, listAllSessionsRowToRecord(r))
	}
	return out
}

func rowToRecord(row gen.GetSessionRow) domain.SessionRecord {
	return domain.SessionRecord{
		UseMemories:                 row.UseMemories,
		WorkflowRef:                 row.WorkflowRef,
		TaskType:                    domain.TaskType(row.TaskType),
		TaskLifecycle:               domain.TaskLifecycle(row.TaskLifecycle),
		TaskCostLimitReached:        row.TaskCostLimitReached != 0,
		TaskOperationID:             row.TaskOperationID,
		TaskGroupID:                 row.TaskGroupID,
		TaskGroupRevision:           row.TaskGroupRevision,
		TaskParentID:                domain.SessionID(row.TaskParentID.String),
		TaskAgentLocked:             row.TaskAgentLocked,
		TaskAgentArchived:           row.TaskAgentArchived,
		TaskAgentStopPending:        row.TaskAgentStopPending,
		TaskAgentTerminalOutput:     row.TaskAgentTerminalOutput,
		TaskAgentTerminalGeneration: row.TaskAgentTerminalGeneration,

		Revision:                  row.Revision,
		ID:                        row.ID,
		ClientRequestID:           row.ClientRequestID,
		ClientRequestHash:         row.ClientRequestHash,
		ClientRequestCommitted:    row.ClientRequestCommitted,
		ProjectID:                 projectIDValue(row.ProjectID),
		AutomationRunID:           row.AutomationRunID,
		AutomationInvocation:      row.AutomationInvocation,
		AutomationLaunchCompleted: row.AutomationLaunchCompleted,
		IssueID:                   row.IssueID,
		Kind:                      taskAgentKind(row.Kind, row.TaskParentID),

		Harness:             row.Harness,
		ReviewerHarness:     row.ReviewerHarness,
		ReviewerConfig:      unmarshalAgentConfig(row.ReviewerAgentConfig),
		AutoReviewEnabled:   row.AutoReviewEnabled && domain.TaskType(row.TaskType).Eligibility().ImplementationReview,
		DisplayName:         row.DisplayName,
		DisplayNameExplicit: row.DisplayNameExplicit,
		Mode:                domain.NormalizeSessionMode(row.SessionMode),
		Activity: domain.Activity{
			State:          row.ActivityState,
			LastActivityAt: row.ActivityLastAt,
		},
		FirstSignalAt:      nullTimeToTime(row.FirstSignalAt),
		IsTerminated:       row.IsTerminated,
		HibernatedAt:       nullTimeToTimePtr(row.HibernatedAt),
		IsPinned:           row.IsPinned,
		PinnedAt:           nullTimeToTimePtr(row.PinnedAt),
		TerminateOnPRMerge: row.TerminateOnPRMerge,
		AutoInjectReview:   row.AutoInjectReview && domain.TaskType(row.TaskType).Eligibility().AutoFixReviewComments,
		AutoInjectCI:       row.AutoInjectCI && domain.TaskType(row.TaskType).Eligibility().AutoFixCI,
		OutputType:         normalizeSessionOutputType(domain.SessionOutputType(row.SessionOutputType)),
		Metadata: domain.SessionMetadata{
			ImportSource:                     unmarshalImportSource(row.ImportSource),
			Branch:                           row.Branch,
			WorkspacePath:                    row.WorkspacePath,
			WorkspaceRepoPath:                row.WorkspaceRepoPath,
			DiffBaseSHA:                      row.DiffBaseSha,
			DiffBaseRef:                      row.DiffBaseRef,
			RuntimeHandleID:                  row.RuntimeHandleID,
			RuntimeLaunchID:                  row.RuntimeLaunchID,
			RuntimeReleasedLaunchID:          row.RuntimeReleasedLaunchID,
			AgentSessionID:                   row.AgentSessionID,
			AgentSessionIDLaunchID:           row.AgentSessionIDLaunchID,
			NativeIdentityObservedAt:         nullTimeToTime(row.NativeIdentityObservedAt),
			Prompt:                           row.Prompt,
			LatestUserPrompt:                 row.LatestUserPrompt,
			LatestUserPromptAt:               nullTimeToTime(row.LatestUserPromptAt),
			LatestInteractionAt:              nullTimeToTime(row.LatestInteractionAt),
			LatestAssistantUpdate:            row.LatestAssistantUpdate,
			LatestAssistantUpdateAt:          nullTimeToTime(row.LatestAssistantUpdateAt),
			ConversationCheckpointState:      row.ConversationCheckpointState,
			ConversationCheckpointGeneration: row.ConversationCheckpointGeneration,
			ConversationCheckpointNativeID:   row.ConversationCheckpointNativeID,
			ConversationCheckpointTurnID:     row.ConversationCheckpointTurnID,
			NativeCheckpointEvidence:         row.NativeCheckpointEvidence,
			ConversationCheckpointUnsettled:  row.ConversationCheckpointUnsettled,
			NativeTranscriptPath:             row.NativeTranscriptPath,
			ClaudeActivityFacts:              row.ClaudeActivityFacts,
			CodexActivityFacts:               row.CodexActivityFacts,
			ArtifactDir:                      row.ArtifactDir,
			BrowserCapabilityVerifier:        row.BrowserCapabilityVerifier,
			ProviderConversationID:           row.ProviderConversationID,
			ControllerGeneration:             row.ControllerGeneration,
			Model:                            row.Model,
			Effort:                           row.Effort,
			Permissions:                      domain.PermissionMode(row.SessionPermissions),
		},
		RequestedOutput:   domain.RequestedOutput(row.RequestedOutput),
		CleanupGeneration: row.CleanupGeneration,
		CreatedAt:         row.CreatedAt,
		UpdatedAt:         row.UpdatedAt,
		ProvisionState:    row.ProvisionState.WithDefault(),
		ProvisionError:    row.ProvisionError,
		ProvisionSteps:    decodeProvisionSteps(row.ProvisionSteps),
		BranchState:       decodeBranchState(row.BranchState),
		BranchNaming:      row.BranchNaming,
		TemporaryBranch:   row.TemporaryBranch,
		IsTaskPreparation: row.IsTaskPreparation,
	}
}

// decodeProvisionSteps reads the start-up checklist. A malformed value reads as
// no checklist. Missing setup evidence never authorizes interrupted-request
// cleanup, and ProvisionState stays the start's authoritative outcome.
func decodeProvisionSteps(raw string) []domain.SessionProvisionStep {
	if raw == "" {
		return nil
	}
	var steps []domain.SessionProvisionStep
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return nil
	}
	return steps
}

// decodeBranchState reads the observed branch facts. A missing or malformed
// value reads as not yet observed, never as a branch with no commits.
func decodeBranchState(raw string) *domain.SessionBranchState {
	if raw == "" {
		return nil
	}
	var state domain.SessionBranchState
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		return nil
	}
	return &state
}

func getSessionRowToRecord(row gen.GetSessionRow) domain.SessionRecord {
	return rowToRecord(row)
}

func listSessionsByProjectRowToRecord(row gen.ListSessionsByProjectRow) domain.SessionRecord {
	return rowToRecord(gen.GetSessionRow(row))
}

func listAllSessionsRowToRecord(row gen.ListAllSessionsRow) domain.SessionRecord {
	return rowToRecord(gen.GetSessionRow(row))
}

func recordToInsert(rec domain.SessionRecord, num int64) gen.InsertSessionParams {
	activity := normalActivity(rec.Activity, rec.CreatedAt)
	return gen.InsertSessionParams{
		UseMemories:                      rec.UseMemories,
		TaskType:                         string(rec.TaskType.WithDefault()),
		ImportSource:                     marshalImportSource(rec.Metadata.ImportSource),
		ID:                               rec.ID,
		ProjectID:                        optionalProjectID(rec.ProjectID),
		Num:                              num,
		TaskParentID:                     sql.NullString{String: string(rec.TaskParentID), Valid: rec.TaskParentID != ""},
		IssueID:                          rec.IssueID,
		Kind:                             storedSessionKind(rec.Kind),
		Harness:                          rec.Harness,
		ReviewerHarness:                  rec.ReviewerHarness,
		ReviewerAgentConfig:              mustMarshalAgentConfig(rec.ReviewerConfig),
		AutoReviewEnabled:                rec.AutoReviewEnabled,
		DisplayName:                      rec.DisplayName,
		DisplayNameExplicit:              rec.DisplayNameExplicit,
		ActivityState:                    activity.State,
		ActivityLastAt:                   activity.LastActivityAt,
		FirstSignalAt:                    timeToNullTime(rec.FirstSignalAt),
		IsTerminated:                     rec.IsTerminated,
		IsPinned:                         rec.IsPinned,
		PinnedAt:                         timePtrToNullTime(rec.PinnedAt),
		Branch:                           rec.Metadata.Branch,
		WorkspacePath:                    rec.Metadata.WorkspacePath,
		WorkspaceRepoPath:                rec.Metadata.WorkspaceRepoPath,
		DiffBaseSha:                      rec.Metadata.DiffBaseSHA,
		DiffBaseRef:                      rec.Metadata.DiffBaseRef,
		RuntimeHandleID:                  rec.Metadata.RuntimeHandleID,
		RuntimeLaunchID:                  rec.Metadata.RuntimeLaunchID,
		AgentSessionID:                   rec.Metadata.AgentSessionID,
		AgentSessionIDLaunchID:           rec.Metadata.AgentSessionIDLaunchID,
		NativeIdentityObservedAt:         timeToNullTime(rec.Metadata.NativeIdentityObservedAt),
		Prompt:                           rec.Metadata.Prompt,
		LatestUserPrompt:                 rec.Metadata.LatestUserPrompt,
		LatestUserPromptAt:               timeToNullTime(rec.Metadata.LatestUserPromptAt),
		LatestAssistantUpdate:            rec.Metadata.LatestAssistantUpdate,
		LatestAssistantUpdateAt:          timeToNullTime(rec.Metadata.LatestAssistantUpdateAt),
		ConversationCheckpointState:      normalizedConversationCheckpointState(rec.Metadata),
		ConversationCheckpointGeneration: rec.Metadata.ConversationCheckpointGeneration,
		ConversationCheckpointNativeID:   rec.Metadata.ConversationCheckpointNativeID,
		ConversationCheckpointTurnID:     rec.Metadata.ConversationCheckpointTurnID,
		NativeCheckpointEvidence:         rec.Metadata.NativeCheckpointEvidence,
		ConversationCheckpointUnsettled:  rec.Metadata.ConversationCheckpointUnsettled,
		NativeTranscriptPath:             rec.Metadata.NativeTranscriptPath,
		TerminateOnPRMerge:               rec.TerminateOnPRMerge,
		AutoInjectReview:                 rec.AutoInjectReview,
		AutoInjectCI:                     rec.AutoInjectCI,
		CleanupGeneration:                rec.CleanupGeneration,
		BrowserCapabilityVerifier:        rec.Metadata.BrowserCapabilityVerifier,
		ArtifactDir:                      rec.Metadata.ArtifactDir,
		SessionOutputType:                string(normalizeSessionOutputType(rec.OutputType)),
		SessionMode:                      domain.NormalizeSessionMode(rec.Mode),
		ProviderConversationID:           rec.Metadata.ProviderConversationID,
		ControllerGeneration:             rec.Metadata.ControllerGeneration,
		Model:                            rec.Metadata.Model,
		Effort:                           rec.Metadata.Effort,
		SessionPermissions:               string(rec.Metadata.Permissions),
		RequestedOutput:                  string(rec.RequestedOutput),
		CreatedAt:                        rec.CreatedAt,
		UpdatedAt:                        rec.UpdatedAt,
		ProvisionState:                   rec.ProvisionState.WithDefault(),
		ProvisionError:                   rec.ProvisionError,
		IsTaskPreparation:                rec.IsTaskPreparation,
		AutomationRunID:                  rec.AutomationRunID,
		AutomationInvocation:             rec.AutomationInvocation,
		AutomationLaunchCompleted:        rec.AutomationLaunchCompleted,
		ClientRequestID:                  rec.ClientRequestID,
		ClientRequestHash:                rec.ClientRequestHash,
	}
}

// Permissions are immutable after insertion (or the focused legacy pin), so
// generic session updates cannot overwrite them with a stale record.
func recordToUpdate(rec domain.SessionRecord) gen.UpdateSessionParams {
	activity := normalActivity(rec.Activity, rec.UpdatedAt)
	return gen.UpdateSessionParams{
		ExpectedRevision:                 rec.Revision,
		ID:                               rec.ID,
		IssueID:                          rec.IssueID,
		Kind:                             storedSessionKind(rec.Kind),
		Harness:                          rec.Harness,
		ReviewerHarness:                  rec.ReviewerHarness,
		ReviewerAgentConfig:              mustMarshalAgentConfig(rec.ReviewerConfig),
		AutoReviewEnabled:                rec.AutoReviewEnabled,
		ActivityState:                    activity.State,
		ActivityLastAt:                   activity.LastActivityAt,
		FirstSignalAt:                    timeToNullTime(rec.FirstSignalAt),
		IsTerminated:                     rec.IsTerminated,
		IsPinned:                         rec.IsPinned,
		PinnedAt:                         timePtrToNullTime(rec.PinnedAt),
		TemporaryBranch:                  rec.Metadata.Branch,
		Branch:                           rec.Metadata.Branch,
		WorkspacePath:                    rec.Metadata.WorkspacePath,
		WorkspaceRepoPath:                rec.Metadata.WorkspaceRepoPath,
		DiffBaseSha:                      rec.Metadata.DiffBaseSHA,
		DiffBaseRef:                      rec.Metadata.DiffBaseRef,
		RuntimeHandleID:                  rec.Metadata.RuntimeHandleID,
		RuntimeLaunchID:                  rec.Metadata.RuntimeLaunchID,
		AgentSessionID:                   rec.Metadata.AgentSessionID,
		AgentSessionIDLaunchID:           rec.Metadata.AgentSessionIDLaunchID,
		NativeIdentityObservedAt:         timeToNullTime(rec.Metadata.NativeIdentityObservedAt),
		Prompt:                           rec.Metadata.Prompt,
		LatestUserPrompt:                 rec.Metadata.LatestUserPrompt,
		LatestUserPromptAt:               timeToNullTime(rec.Metadata.LatestUserPromptAt),
		LatestAssistantUpdate:            rec.Metadata.LatestAssistantUpdate,
		LatestAssistantUpdateAt:          timeToNullTime(rec.Metadata.LatestAssistantUpdateAt),
		ConversationCheckpointState:      normalizedConversationCheckpointState(rec.Metadata),
		ConversationCheckpointGeneration: rec.Metadata.ConversationCheckpointGeneration,
		ConversationCheckpointNativeID:   rec.Metadata.ConversationCheckpointNativeID,
		ConversationCheckpointTurnID:     rec.Metadata.ConversationCheckpointTurnID,
		NativeCheckpointEvidence:         rec.Metadata.NativeCheckpointEvidence,
		ConversationCheckpointUnsettled:  rec.Metadata.ConversationCheckpointUnsettled,
		NativeTranscriptPath:             rec.Metadata.NativeTranscriptPath,
		TerminateOnPRMerge:               rec.TerminateOnPRMerge,
		AutoInjectReview:                 rec.AutoInjectReview,
		AutoInjectCI:                     rec.AutoInjectCI,
		CleanupGeneration:                rec.CleanupGeneration,
		BrowserCapabilityVerifier:        rec.Metadata.BrowserCapabilityVerifier,
		ProviderConversationID:           rec.Metadata.ProviderConversationID,
		ControllerGeneration:             rec.Metadata.ControllerGeneration,
		Model:                            rec.Metadata.Model,
		Effort:                           rec.Metadata.Effort,
		UpdatedAt:                        rec.UpdatedAt,
		AutomationLaunchCompleted:        rec.AutomationLaunchCompleted,
	}
}

func marshalAgentConfig(cfg domain.AgentConfig) (string, error) {
	if cfg.IsZero() {
		return "", nil
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		return "", fmt.Errorf("marshal agent config: %w", err)
	}
	return string(data), nil
}

func mustMarshalAgentConfig(cfg domain.AgentConfig) string {
	data, err := marshalAgentConfig(cfg)
	if err != nil {
		panic(err)
	}
	return data
}

func unmarshalAgentConfig(data string) domain.AgentConfig {
	if data == "" {
		return domain.AgentConfig{}
	}
	var cfg domain.AgentConfig
	if err := json.Unmarshal([]byte(data), &cfg); err != nil {
		return domain.AgentConfig{}
	}
	return cfg
}

func normalizedConversationCheckpointState(metadata domain.SessionMetadata) domain.ConversationCheckpointState {
	if metadata.ConversationCheckpointState != "" {
		return metadata.ConversationCheckpointState
	}
	if metadata.LatestUserPrompt != "" || metadata.LatestAssistantUpdate != "" {
		return domain.ConversationCheckpointLegacy
	}
	return domain.ConversationCheckpointEmpty
}

func normalizeSessionOutputType(v domain.SessionOutputType) domain.SessionOutputType {
	if v == "" {
		return domain.SessionOutputNone
	}
	return v
}

// nullTimeToTime / timeToNullTime bridge the nullable first_signal_at column
// to the domain's zero-time convention (zero = no signal received yet).
func nullTimeToTime(t sql.NullTime) time.Time {
	if !t.Valid {
		return time.Time{}
	}
	return t.Time
}

func timeToNullTime(t time.Time) sql.NullTime {
	if t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t, Valid: true}
}

func nullTimeToTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

func timePtrToNullTime(t *time.Time) sql.NullTime {
	if t == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *t, Valid: true}
}

func normalActivity(a domain.Activity, fallback time.Time) domain.Activity {
	if a.State == "" {
		a.State = domain.ActivityIdle
	}
	if a.LastActivityAt.IsZero() {
		a.LastActivityAt = fallback
	}
	if a.LastActivityAt.IsZero() {
		a.LastActivityAt = time.Now().UTC()
	}
	// The driver stores a time.Time by its String() form, so the zone and any
	// monotonic reading survive into the column. Rows written from a local-zone
	// clock ("… +0700 +07 m=+995.1") then stop comparing as timestamps against
	// UTC rows, and activity_last_at is compared directly in SQL — the
	// activity predicates are one such comparison, and a mismatched row silently
	// matches zero rows there. Normalize every writer's value here
	// rather than trusting each caller's clock.
	a.LastActivityAt = a.LastActivityAt.UTC()
	return a
}

func marshalImportSource(source *domain.SessionImportSource) string {
	if source == nil {
		return ""
	}
	b, _ := json.Marshal(source)
	return string(b)
}

func unmarshalImportSource(raw string) *domain.SessionImportSource {
	if raw == "" {
		return nil
	}
	var source domain.SessionImportSource
	if json.Unmarshal([]byte(raw), &source) != nil {
		return nil
	}
	return &source
}

// validateSessionAutomation reads the inherited root type inside the mutation
// transaction. Clearing a switch remains possible for every workflow.
func validateSessionAutomation(ctx context.Context, q *gen.Queries, id domain.SessionID, review, ci, comments bool) error {
	rec, err := q.GetSession(ctx, id)
	if err != nil {
		return err
	}
	return domain.TaskType(rec.TaskType).ValidateAutomation(review, false, ci, comments)
}

// ListTaskOrderFacts returns one projection per open project lead.
func (s *Store) ListTaskOrderFacts(ctx context.Context, project domain.ProjectID) (map[domain.SessionID]domain.TaskOrderFacts, error) {
	rows, err := s.qr.ListTaskOrderFacts(ctx, &project)
	if err != nil {
		return nil, err
	}
	facts := make(map[domain.SessionID]domain.TaskOrderFacts, len(rows))
	for _, row := range rows {
		facts[row.ID] = domain.TaskOrderFacts{
			CreatedAt: row.CreatedAt, AwaitingReview: row.AwaitingReview != 0,
			CancelledRequest: row.CancelledRequest != 0, QueueBlockerID: row.QueueBlockerID,
		}
	}
	return facts, nil
}

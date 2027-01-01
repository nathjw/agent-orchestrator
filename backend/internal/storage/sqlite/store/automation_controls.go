package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func (s *Store) AutomationFeed(ctx context.Context, before, limit int64) ([]domain.AutomationRun, error) {
	rows, err := s.qr.AutomationFeed(ctx, gen.AutomationFeedParams{BeforeSequence: before, PageLimit: limit})
	return automationRunsFromGen(rows), err
}

func controlReceipt(ctx context.Context, q *gen.Queries, req domain.AutomationRequest) (domain.AutomationControlResult, bool, error) {
	var res domain.AutomationControlResult
	found, err := readAutomationReceipt(ctx, q, req, &res)
	return res, found, err
}

func (s *Store) ControlReceipt(ctx context.Context, req domain.AutomationRequest) (domain.AutomationControlResult, bool, error) {
	return controlReceipt(ctx, s.qr, req)
}

// ApplyAutomationControl serializes with claim, reservation and definition
// edits. Replaying the receipt never repeats an external stop or a launch.
func (s *Store) ApplyAutomationControl(ctx context.Context, req domain.AutomationRequest, cmd domain.AutomationControl, next domain.AutomationRun, now time.Time) (domain.AutomationControlResult, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var res domain.AutomationControlResult
	var replay bool
	err := s.inTx(ctx, "control automation", func(q *gen.Queries) error {
		var err error
		res, replay, err = controlReceipt(ctx, q, req)
		if err != nil || replay {
			return err
		}
		a, err := q.GetAutomation(ctx, cmd.AutomationID)
		if err != nil {
			return err
		}
		if a.Revision != cmd.ExpectedRevision || a.ArchivedAt.Valid && cmd.Action != domain.AutomationRestore && cmd.Action != domain.AutomationStop {
			return domain.ErrAutomationChanged
		}
		if cmd.Action == domain.AutomationResetCheckpoint {
			if cmd.ExpectedGeneration == nil {
				return domain.ErrAutomationChanged
			}
			row, err := q.AdvanceAutomationCheckpoint(ctx, gen.AdvanceAutomationCheckpointParams{ID: a.ID, CheckpointGeneration: *cmd.ExpectedGeneration, CheckpointName: a.CheckpointName, CheckpointFiles: "[]"})
			if err != nil {
				return err
			}
			saved := automationFromGen(row)
			res.Automation = &saved
		} else if cmd.Action == domain.AutomationArchive || cmd.Action == domain.AutomationRestore {
			row, err := q.ArchiveAutomation(ctx, gen.ArchiveAutomationParams{ID: a.ID, Revision: a.Revision, UpdatedAt: now, ArchivedAt: sql.NullTime{Time: now, Valid: cmd.Action == domain.AutomationArchive}})
			if err != nil {
				return err
			}
			saved := automationFromGen(row)
			res.Automation = &saved
		} else {
			row, err := applyRunControl(ctx, q, req, cmd, next, now)
			if err != nil {
				return err
			}
			saved := automationRunFromGen(row)
			res.Run = &saved
		}
		return insertAutomationReceipt(ctx, q, req, res)
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrAutomationChanged
	}
	return res, replay, err
}

func applyRunControl(ctx context.Context, q *gen.Queries, req domain.AutomationRequest, cmd domain.AutomationControl, next domain.AutomationRun, now time.Time) (gen.AutomationRun, error) {
	var run gen.AutomationRun
	if cmd.Action != domain.AutomationRunNow {
		var err error
		run, err = q.GetAutomationRun(ctx, cmd.RunID)
		if err != nil {
			return run, err
		}
		if run.AutomationID != cmd.AutomationID || cmd.ExpectedAttempt == nil || run.AttemptCount != *cmd.ExpectedAttempt {
			return run, domain.ErrAutomationChanged
		}
	}
	var retryContext string
	if next.RetryContext != nil {
		data, err := json.Marshal(next.RetryContext)
		if err != nil {
			return run, err
		}
		retryContext = string(data)
	}
	switch cmd.Action {
	case domain.AutomationRetryFinalization:
		return retryCheckpoint(ctx, q, run, cmd, now)
	case domain.AutomationRunNow, domain.AutomationRetryRun:
		args := gen.QueueAutomationRequestParams{AutomationID: cmd.AutomationID, Revision: cmd.ExpectedRevision, RunID: next.ID, Now: now, RequestID: nullableString(req.ID), Source: "manual"}
		if cmd.MarkPendingOverride != nil {
			args.MarkPendingOverride = sql.NullBool{Bool: *cmd.MarkPendingOverride, Valid: true}
		}
		if cmd.Action == domain.AutomationRetryRun {
			if next.RetryContext == nil || (run.Status != domain.AutomationRunFailed && run.Status != domain.AutomationRunCancelled) {
				return run, domain.ErrAutomationChanged
			}
			completed, err := q.HasCompletedAutomationAncestor(ctx, run.ID)
			if err != nil {
				return run, err
			}
			if completed {
				return run, domain.ErrAutomationChanged
			}
			args.EventInput = run.EventInput
			args.Source, args.RetryOf, args.RetryContext = "retry", nullableString(string(run.ID)), retryContext
		}
		return q.QueueAutomationRequest(ctx, args)
	case domain.AutomationRelease:
		return q.ReleaseHeldAutomation(ctx, gen.ReleaseHeldAutomationParams{ID: run.ID, RetryContext: retryContext, UpdatedAt: now, CurrentRevision: sql.NullInt64{Int64: cmd.ExpectedRevision, Valid: true}})
	case domain.AutomationSkip:
		return q.SkipHeldAutomation(ctx, gen.SkipHeldAutomationParams{ID: run.ID, UpdatedAt: now, FinishedAt: timePtrToNullTime(&now), ErrorMessage: nullableString(cmd.Reason)})
	case domain.AutomationStop:
		row, err := q.RequestAutomationStop(ctx, gen.RequestAutomationStopParams{ID: run.ID, AttemptCount: run.AttemptCount, Now: now})
		if err != nil || row.SessionID != nil || row.Status == domain.AutomationRunRunning {
			return row, err
		}
		return q.CancelAutomationRun(ctx, gen.CancelAutomationRunParams{ID: run.ID, AttemptCount: run.AttemptCount, FinishedAt: timePtrToNullTime(&now), UpdatedAt: now})
	default:
		return run, domain.ErrAutomationChanged
	}
}

func (s *Store) FinishAutomationStop(ctx context.Context, run domain.AutomationRun, uncertainty string, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if uncertainty != "" {
		return s.qw.UncertainAutomationStop(ctx, gen.UncertainAutomationStopParams{ID: run.ID, AttemptCount: run.AttemptCount, UpdatedAt: now, ErrorMessage: nullableString(uncertainty)})
	}
	_, err := s.qw.CancelAutomationRun(ctx, gen.CancelAutomationRunParams{ID: run.ID, AttemptCount: run.AttemptCount, UpdatedAt: now, FinishedAt: timePtrToNullTime(&now)})
	return err
}

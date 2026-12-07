package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// UpsertReview inserts the per-worker, per-harness review row, or reuses the
// existing one by refreshing its handle/native-session state.
func (s *Store) UpsertReview(ctx context.Context, r domain.Review) error {
	_, err := taskWriteUnderLease(ctx, s, r.SessionID, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, r.SessionID) }, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		apply := func() error {
			old, err := q.GetReviewBySessionAndHarness(ctx, gen.GetReviewBySessionAndHarnessParams{SessionID: r.SessionID, Harness: r.Harness})
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			newExecution := errors.Is(err, sql.ErrNoRows) || (r.ReviewerHandleID != "" && r.ReviewerHandleID != old.ReviewerHandleID) || (r.ReviewerLaunchID != "" && r.ReviewerLaunchID != old.ReviewerLaunchID) || (r.ControllerGeneration != "" && r.ControllerGeneration != old.ControllerGeneration) || (!r.IsArchived && old.IsArchived) || (r.ReviewerActivityState != domain.ActivityExited && old.ReviewerActivityState == string(domain.ActivityExited))
			if newExecution {
				if err := requireTaskExecution(ctx, q, r.SessionID); err != nil {
					return err
				}
			}

			if r.InterfaceMode == "" && r.Slot != "" {
				r.InterfaceMode = domain.ReviewerInterfaceTUI
			}
			if r.InterfaceMode == "" {
				existing, err := q.GetReviewBySessionAndHarness(ctx, gen.GetReviewBySessionAndHarnessParams{SessionID: r.SessionID, Harness: r.Harness})
				switch {
				case err == nil:
					r.InterfaceMode = domain.ReviewerInterfaceMode(existing.InterfaceMode)
				case errors.Is(err, sql.ErrNoRows):
					r.InterfaceMode = domain.ReviewerInterfaceTUI
				default:
					return fmt.Errorf("get review interface mode: %w", err)
				}
			}
			return q.UpsertReview(ctx, reviewParams(r))
		}
		return struct{}{}, apply()
	})
	return err
}

func reviewParams(r domain.Review) gen.UpsertReviewParams {
	config, _ := json.Marshal(r.AgentConfig)
	return gen.UpsertReviewParams{
		Slot: r.Slot, AgentConfigJson: string(config),
		ID:                     r.ID,
		SessionID:              r.SessionID,
		ProjectID:              r.ProjectID,
		Harness:                r.Harness,
		PRURL:                  r.PRURL,
		ReviewerHandleID:       r.ReviewerHandleID,
		AgentSessionID:         r.AgentSessionID,
		ReviewerActivityState:  string(r.ReviewerActivityState),
		ReviewerLaunchID:       r.ReviewerLaunchID,
		InterfaceMode:          string(r.InterfaceMode),
		ProviderConversationID: r.ProviderConversationID,
		ControllerGeneration:   r.ControllerGeneration,
		ControllerError:        r.ControllerError,
		IsArchived:             r.IsArchived,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

// SetReviewInterfaceMode persists the surface before its controller starts.
func (s *Store) SetReviewInterfaceMode(ctx context.Context, id string, mode domain.ReviewerInterfaceMode, now time.Time) (bool, error) {
	review, err := s.qr.GetReviewByID(ctx, id)
	if err != nil {
		return false, err
	}
	return taskExecutionWrite(ctx, s, review.SessionID, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.SetReviewInterfaceMode(ctx, gen.SetReviewInterfaceModeParams{
			InterfaceMode: string(mode),
			Column2:       string(mode),
			Column3:       string(mode),
			Column4:       string(mode),
			UpdatedAt:     now,
			ID:            id,
		})
		return n > 0, err
	})
}

// RestoreReviewLaunchState puts the previous reviewer back after a replacement
// launch fails, including the identifiers cleared while changing surfaces.
func (s *Store) RestoreReviewLaunchState(ctx context.Context, review domain.Review, now time.Time) (bool, error) {
	current, err := s.qr.GetReviewByID(ctx, review.ID)
	if err != nil {
		return false, err
	}
	if current.SessionID != review.SessionID {
		return false, domain.ErrTaskChanged
	}

	return taskExecutionWrite(ctx, s, review.SessionID, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.RestoreReviewLaunchState(ctx, gen.RestoreReviewLaunchStateParams{
			PRURL: review.PRURL, InterfaceMode: string(review.InterfaceMode), ReviewerHandleID: review.ReviewerHandleID,
			AgentSessionID: review.AgentSessionID, ReviewerActivityState: string(review.ReviewerActivityState),
			ReviewerLaunchID: review.ReviewerLaunchID, ProviderConversationID: review.ProviderConversationID,
			ControllerGeneration: review.ControllerGeneration, ControllerError: review.ControllerError, IsArchived: review.IsArchived,
			UpdatedAt: now, ID: review.ID,
		})
		return n > 0, err
	})
}

// GetReviewBySession returns the latest review row for a worker session,
// ok=false if none.
func (s *Store) GetReviewBySession(ctx context.Context, id domain.SessionID) (domain.Review, bool, error) {
	row, err := s.qr.GetReviewBySession(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Review{}, false, nil
	}
	if err != nil {
		return domain.Review{}, false, fmt.Errorf("get review by session %s: %w", id, err)
	}
	return reviewFromGetReviewBySessionRow(row), true, nil
}

// GetReviewBySessionAndHarness returns the review row for one reviewer harness
// on a worker session, ok=false if none.
func (s *Store) GetReviewBySessionAndHarness(ctx context.Context, id domain.SessionID, harness domain.ReviewerHarness) (domain.Review, bool, error) {
	row, err := s.qr.GetReviewBySessionAndHarness(ctx, gen.GetReviewBySessionAndHarnessParams{SessionID: id, Harness: harness})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Review{}, false, nil
	}
	if err != nil {
		return domain.Review{}, false, fmt.Errorf("get review by session %s harness %s: %w", id, harness, err)
	}
	return reviewFromGetReviewBySessionAndHarnessRow(row), true, nil
}

// GetReviewByID returns one reviewer session row by its stable review id.
func (s *Store) GetReviewByID(ctx context.Context, id string) (domain.Review, bool, error) {
	row, err := s.qr.GetReviewByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Review{}, false, nil
	}
	if err != nil {
		return domain.Review{}, false, fmt.Errorf("get review %s: %w", id, err)
	}
	return reviewFromReview(row), true, nil
}

// ListReviewsBySession returns every harness-specific review row for a worker
// session, newest first.
func (s *Store) ListReviewsBySession(ctx context.Context, id domain.SessionID) ([]domain.Review, error) {
	rows, err := s.qr.ListReviewsBySession(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list reviews for session %s: %w", id, err)
	}
	out := make([]domain.Review, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewFromListReviewsBySessionRow(row))
	}
	return out, nil
}

// ListLiveReviewerHandles returns every review row currently holding a live
// TUI reviewer pane, across every project and session (including one whose
// worker has since terminated) — the only lookup for a reviewer process that
// has no session row of its own.
func (s *Store) ListLiveReviewerHandles(ctx context.Context) ([]domain.ReviewerHandle, error) {
	rows, err := s.qr.ListLiveReviewerHandles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list live reviewer handles: %w", err)
	}
	out := make([]domain.ReviewerHandle, 0, len(rows))
	for _, row := range rows {
		out = append(out, domain.ReviewerHandle{
			ReviewID: row.ID, SessionID: row.SessionID, Harness: row.Harness, HandleID: row.ReviewerHandleID,
		})
	}
	return out, nil
}

// ClaimReviewChatController records ownership of a reviewer chat controller.
func (s *Store) ClaimReviewChatController(ctx context.Context, id, providerID, generation string, now time.Time) (bool, error) {
	review, err := s.qr.GetReviewByID(ctx, id)
	if err != nil {
		return false, err
	}
	return taskExecutionWrite(ctx, s, review.SessionID, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.ClaimReviewChatController(ctx, gen.ClaimReviewChatControllerParams{ProviderConversationID: providerID, ControllerGeneration: generation, UpdatedAt: now, ID: id})
		return n > 0, err
	})
}

// RecordReviewChatControllerError records the most recent controller failure.
func (s *Store) RecordReviewChatControllerError(ctx context.Context, id, message string, now time.Time) (bool, error) {
	review, err := s.qr.GetReviewByID(ctx, id)
	if err != nil {
		return false, err
	}
	return taskWriteUnderLease(ctx, s, review.SessionID, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, review.SessionID) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.RecordReviewChatControllerError(ctx, gen.RecordReviewChatControllerErrorParams{ControllerError: message, UpdatedAt: now, ID: id})
		return n > 0, err
	})
}

// ListRecoverableChatReviews returns durable reviewer chats eligible for recovery.
func (s *Store) ListRecoverableChatReviews(ctx context.Context) ([]domain.Review, error) {
	rows, err := s.qr.ListRecoverableChatReviews(ctx)
	if err != nil {
		return nil, fmt.Errorf("list recoverable reviewer chats: %w", err)
	}
	out := make([]domain.Review, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewFromListRecoverableChatReviewsRow(row))
	}
	return out, nil
}

// ClearReviewerHandle removes all persisted terminal handles for a worker
// after a hard reviewer pane teardown.
func (s *Store) ClearReviewerHandle(ctx context.Context, id domain.SessionID) error {
	_, err := taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		return struct{}{}, q.ClearReviewerHandle(ctx, id)
	})
	return err
}

// ClearReviewerHandleByHarness removes only the runtime handle for one
// reviewer harness, preserving its native agent session id for later restore.
func (s *Store) ClearReviewerHandleByHarness(ctx context.Context, id domain.SessionID, harness domain.ReviewerHarness) error {
	_, err := taskWriteUnderLease(ctx, s, id, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, id) }, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		return struct{}{}, q.ClearReviewerHandleByHarness(ctx, gen.ClearReviewerHandleByHarnessParams{SessionID: id, Harness: harness})
	})
	return err
}

// UpdateReviewAgentSessionID records engine-owned reviewer native session
// metadata without applying the reviewer-hook launch generation fence.
func (s *Store) UpdateReviewAgentSessionID(ctx context.Context, id, agentSessionID string) (bool, error) {
	review, err := s.qr.GetReviewByID(ctx, id)
	if err != nil {
		return false, err
	}
	return taskWriteUnderLease(ctx, s, review.SessionID, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, review.SessionID) }, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.UpdateReviewAgentSessionID(ctx, gen.UpdateReviewAgentSessionIDParams{
			AgentSessionID: agentSessionID,
			ID:             id,
		})
		if err != nil {
			return false, err
		}
		return n > 0, nil
	})
}

// UpdateReviewActivity records the native reviewer conversation id and/or
// reviewer activity reported by the reviewer harness hooks.
func (s *Store) UpdateReviewActivity(ctx context.Context, id string, state domain.ActivityState, agentSessionID, launchID string) (bool, error) {
	review, err := s.qr.GetReviewByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	applied, err := taskWriteUnderLease(ctx, s, review.SessionID, func(ctx context.Context, q *gen.Queries) error {
		return requireTaskObservation(ctx, q, review.SessionID)
	}, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.UpdateReviewActivity(ctx, gen.UpdateReviewActivityParams{
			Column1:               agentSessionID,
			AgentSessionID:        agentSessionID,
			Column3:               state,
			ReviewerActivityState: string(state),
			Column6:               launchID,
			ReviewerLaunchID:      launchID,
			Column8:               launchID,
			ID:                    id,
		})
		if err != nil {
			return false, err
		}
		return n > 0, nil
	})
	if errors.Is(err, domain.ErrTaskExecutionClosed) {
		return false, nil
	}
	return applied, err
}

// InsertReviewRun records a new review pass. A unique-constraint hit on the
// (session_id, pr_url, target_sha) index (migration 0020) is surfaced as the sentinel
// domain.ErrDuplicateReviewRun so the engine can fall back to the existing run.
func (s *Store) InsertReviewRun(ctx context.Context, r domain.ReviewRun) error {
	_, err := taskExecutionWrite(ctx, s, r.SessionID, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		apply := func() error {
			if r.TriggerSource == "" {
				r.TriggerSource = domain.ReviewTriggerManual
			}
			request, requestErr := q.GetReviewRequest(ctx, r.ID)
			if requestErr == nil {
				if request.State != "pending" || request.TaskID != string(r.SessionID) || request.TargetSha != r.TargetSHA {
					return domain.ErrTaskRequestConflict
				}
				if err := requireReviewRequestExecution(ctx, q, r.SessionID); err != nil {
					return err
				}
			} else if !errors.Is(requestErr, sql.ErrNoRows) {
				return requestErr
			}
			err := q.InsertReviewRun(ctx, reviewRunParams(r))
			if isSQLiteUnique(err) {
				return fmt.Errorf("insert review run: %w", domain.ErrDuplicateReviewRun)
			}
			return err
		}
		return struct{}{}, apply()
	})
	return err
}

func reviewRunParams(r domain.ReviewRun) gen.InsertReviewRunParams {
	return gen.InsertReviewRunParams{
		ParentRunID: r.ParentRunID, PanelSnapshot: r.PanelSnapshot, PanelDispatched: r.PanelDispatched,
		ID:               r.ID,
		ReviewID:         r.ReviewID,
		SessionID:        r.SessionID,
		BatchID:          r.BatchID,
		Harness:          r.Harness,
		TriggerSource:    r.TriggerSource,
		PRURL:            r.PRURL,
		TargetSha:        r.TargetSHA,
		Status:           r.Status,
		Verdict:          r.Verdict,
		Body:             r.Body,
		GithubReviewID:   r.GithubReviewID,
		CreatedAt:        r.CreatedAt,
		AutoInjectReview: r.AutoInjectReview,
	}
}

// UpdateReviewRunResult sets the status/verdict/body and the GitHub review id of
// a running review pass.
func (s *Store) UpdateReviewRunResult(ctx context.Context, id string, status domain.ReviewRunStatus, verdict domain.ReviewVerdict, body, githubReviewID string, autoInjectReview bool) (bool, error) {
	if status == domain.ReviewRunRunning {
		return false, errors.New("review result cannot restart execution")
	}

	run, err := s.qr.GetReviewRun(ctx, id)
	if err != nil {
		return false, err
	}
	return taskAcknowledgementWrite(ctx, s, run.SessionID, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.UpdateReviewRunResult(ctx, gen.UpdateReviewRunResultParams{
			Status:           status,
			Verdict:          verdict,
			Body:             body,
			GithubReviewID:   githubReviewID,
			AutoInjectReview: autoInjectReview,
			ID:               id,
		})
		if err != nil {
			return false, err
		}
		return n > 0, nil
	})
}

// SupersedeStaleRunningReviewRuns marks older running unverdicted passes for a
// worker failed before starting a review for a newer commit.
func (s *Store) SupersedeStaleRunningReviewRuns(ctx context.Context, sessionID domain.SessionID, prURL, targetSHA, body string) (int64, error) {

	return taskAcknowledgementWrite(ctx, s, sessionID, func(ctx context.Context, q *gen.Queries) (int64, error) {
		return q.SupersedeStaleRunningReviewRuns(ctx, gen.SupersedeStaleRunningReviewRunsParams{
			Body:      body,
			SessionID: sessionID,
			PRURL:     prURL,
			TargetSha: targetSHA,
		})
	})
}

// CancelRunningReviewRunsBySession marks all currently running review passes
// for a worker cancelled.
func (s *Store) CancelRunningReviewRunsBySession(ctx context.Context, sessionID domain.SessionID, body string) (int64, error) {

	return taskAcknowledgementWrite(ctx, s, sessionID, func(ctx context.Context, q *gen.Queries) (int64, error) {
		return q.CancelRunningReviewRunsBySession(ctx, gen.CancelRunningReviewRunsBySessionParams{
			Body:      body,
			SessionID: sessionID,
		})
	})
}

// CancelRunningReviewRunsBySessionAndHarness marks currently running review
// passes for a single reviewer harness as cancelled.
func (s *Store) CancelRunningReviewRunsBySessionAndHarness(ctx context.Context, sessionID domain.SessionID, harness domain.ReviewerHarness, body string) (int64, error) {

	return taskAcknowledgementWrite(ctx, s, sessionID, func(ctx context.Context, q *gen.Queries) (int64, error) {
		return q.CancelRunningReviewRunsBySessionAndHarness(ctx, gen.CancelRunningReviewRunsBySessionAndHarnessParams{
			Body:      body,
			SessionID: sessionID,
			Harness:   harness,
		})
	})
}

// GetReviewRun returns one review pass by id.
func (s *Store) GetReviewRun(ctx context.Context, id string) (domain.ReviewRun, bool, error) {
	row, err := s.qr.GetReviewRun(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewRun{}, false, nil
	}
	if err != nil {
		return domain.ReviewRun{}, false, fmt.Errorf("get review run %s: %w", id, err)
	}
	return reviewRunFromRow(row), true, nil
}

// GetReviewRunBySessionPRAndSHA returns the most recent review pass for a
// worker session, PR, and commit, ok=false if none. It lets a repeat trigger for
// the same PR head short-circuit to the existing run without colliding with
// another PR that happens to share the same head commit.
func (s *Store) GetReviewRunBySessionPRAndSHA(ctx context.Context, id domain.SessionID, prURL, targetSHA string) (domain.ReviewRun, bool, error) {
	row, err := s.qr.GetReviewRunBySessionPRAndSHA(ctx, gen.GetReviewRunBySessionPRAndSHAParams{SessionID: id, PRURL: prURL, TargetSha: targetSHA})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewRun{}, false, nil
	}
	if err != nil {
		return domain.ReviewRun{}, false, fmt.Errorf("get review run for session %s pr %s sha %s: %w", id, prURL, targetSHA, err)
	}
	return reviewRunFromRow(row), true, nil
}

// GetReviewRunBySessionPRSHAAndHarness returns the most recent review pass for
// a worker session, PR, commit, and reviewer harness, ok=false if none.
func (s *Store) GetReviewRunBySessionPRSHAAndHarness(ctx context.Context, id domain.SessionID, prURL, targetSHA string, harness domain.ReviewerHarness) (domain.ReviewRun, bool, error) {
	row, err := s.qr.GetReviewRunBySessionPRSHAAndHarness(ctx, gen.GetReviewRunBySessionPRSHAAndHarnessParams{SessionID: id, PRURL: prURL, TargetSha: targetSHA, Harness: harness})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewRun{}, false, nil
	}
	if err != nil {
		return domain.ReviewRun{}, false, fmt.Errorf("get review run for session %s pr %s sha %s harness %s: %w", id, prURL, targetSHA, harness, err)
	}
	return reviewRunFromRow(row), true, nil
}

// ListReviewRunsBySession returns all review passes for a worker session, newest first.
func (s *Store) ListReviewRunsBySession(ctx context.Context, id domain.SessionID) ([]domain.ReviewRun, error) {
	rows, err := s.qr.ListReviewRunsBySession(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list review runs for session %s: %w", id, err)
	}
	out := make([]domain.ReviewRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewRunFromRow(row))
	}
	return out, nil
}

// ListRunningReviewRunsBySession returns only currently running unverdicted
// review passes for a worker session, newest first.
func (s *Store) ListRunningReviewRunsBySession(ctx context.Context, id domain.SessionID) ([]domain.ReviewRun, error) {
	rows, err := s.qr.ListRunningReviewRunsBySession(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list running review runs for session %s: %w", id, err)
	}
	out := make([]domain.ReviewRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewRunFromRow(row))
	}
	return out, nil
}

// ListReviewRunsByBatch returns all passes in one trigger-created batch, oldest first.
func (s *Store) ListReviewRunsByBatch(ctx context.Context, id domain.SessionID, batchID string) ([]domain.ReviewRun, error) {
	rows, err := s.qr.ListReviewRunsByBatch(ctx, gen.ListReviewRunsByBatchParams{SessionID: id, BatchID: batchID})
	if err != nil {
		return nil, fmt.Errorf("list review runs for session %s batch %s: %w", id, batchID, err)
	}
	out := make([]domain.ReviewRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewRunFromRow(row))
	}
	return out, nil
}

func reviewFromGetReviewBySessionRow(r gen.GetReviewBySessionRow) domain.Review {
	return domain.Review{
		Slot: r.Slot, AgentConfig: decodeReviewConfig(r.AgentConfigJson),
		ID:                     r.ID,
		SessionID:              r.SessionID,
		ProjectID:              r.ProjectID,
		Harness:                r.Harness,
		PRURL:                  r.PRURL,
		ReviewerHandleID:       r.ReviewerHandleID,
		AgentSessionID:         r.AgentSessionID,
		ReviewerActivityState:  domain.ActivityState(r.ReviewerActivityState),
		ReviewerLaunchID:       r.ReviewerLaunchID,
		InterfaceMode:          domain.ReviewerInterfaceMode(r.InterfaceMode),
		ProviderConversationID: r.ProviderConversationID,
		ControllerGeneration:   r.ControllerGeneration,
		ControllerError:        r.ControllerError,
		IsArchived:             r.IsArchived,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

func reviewFromGetReviewBySessionAndHarnessRow(r gen.GetReviewBySessionAndHarnessRow) domain.Review {
	return domain.Review{
		Slot: r.Slot, AgentConfig: decodeReviewConfig(r.AgentConfigJson),
		ID:                     r.ID,
		SessionID:              r.SessionID,
		ProjectID:              r.ProjectID,
		Harness:                r.Harness,
		PRURL:                  r.PRURL,
		ReviewerHandleID:       r.ReviewerHandleID,
		AgentSessionID:         r.AgentSessionID,
		ReviewerActivityState:  domain.ActivityState(r.ReviewerActivityState),
		ReviewerLaunchID:       r.ReviewerLaunchID,
		InterfaceMode:          domain.ReviewerInterfaceMode(r.InterfaceMode),
		ProviderConversationID: r.ProviderConversationID,
		ControllerGeneration:   r.ControllerGeneration,
		ControllerError:        r.ControllerError,
		IsArchived:             r.IsArchived,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

func reviewFromListReviewsBySessionRow(r gen.ListReviewsBySessionRow) domain.Review {
	return domain.Review{
		Slot: r.Slot, AgentConfig: decodeReviewConfig(r.AgentConfigJson),
		ID:                     r.ID,
		SessionID:              r.SessionID,
		ProjectID:              r.ProjectID,
		Harness:                r.Harness,
		PRURL:                  r.PRURL,
		ReviewerHandleID:       r.ReviewerHandleID,
		AgentSessionID:         r.AgentSessionID,
		ReviewerActivityState:  domain.ActivityState(r.ReviewerActivityState),
		ReviewerLaunchID:       r.ReviewerLaunchID,
		InterfaceMode:          domain.ReviewerInterfaceMode(r.InterfaceMode),
		ProviderConversationID: r.ProviderConversationID,
		ControllerGeneration:   r.ControllerGeneration,
		ControllerError:        r.ControllerError,
		IsArchived:             r.IsArchived,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

func reviewFromReview(r gen.GetReviewByIDRow) domain.Review {
	return domain.Review{
		Slot: r.Slot, AgentConfig: decodeReviewConfig(r.AgentConfigJson),
		ID:                     r.ID,
		SessionID:              r.SessionID,
		ProjectID:              r.ProjectID,
		Harness:                r.Harness,
		PRURL:                  r.PRURL,
		ReviewerHandleID:       r.ReviewerHandleID,
		AgentSessionID:         r.AgentSessionID,
		ReviewerActivityState:  domain.ActivityState(r.ReviewerActivityState),
		ReviewerLaunchID:       r.ReviewerLaunchID,
		InterfaceMode:          domain.ReviewerInterfaceMode(r.InterfaceMode),
		ProviderConversationID: r.ProviderConversationID,
		ControllerGeneration:   r.ControllerGeneration,
		ControllerError:        r.ControllerError,
		IsArchived:             r.IsArchived,
		CreatedAt:              r.CreatedAt,
		UpdatedAt:              r.UpdatedAt,
	}
}

func reviewFromListRecoverableChatReviewsRow(r gen.ListRecoverableChatReviewsRow) domain.Review {
	return domain.Review{Slot: r.Slot, AgentConfig: decodeReviewConfig(r.AgentConfigJson), ID: r.ID, SessionID: r.SessionID, ProjectID: r.ProjectID, Harness: r.Harness, PRURL: r.PRURL, ReviewerHandleID: r.ReviewerHandleID, AgentSessionID: r.AgentSessionID, ReviewerActivityState: domain.ActivityState(r.ReviewerActivityState), ReviewerLaunchID: r.ReviewerLaunchID, InterfaceMode: domain.ReviewerInterfaceMode(r.InterfaceMode), ProviderConversationID: r.ProviderConversationID, ControllerGeneration: r.ControllerGeneration, ControllerError: r.ControllerError, IsArchived: r.IsArchived, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func reviewRunFromRow(r gen.ReviewRun) domain.ReviewRun {
	var deliveredAt *time.Time
	if r.DeliveredAt.Valid {
		t := r.DeliveredAt.Time
		deliveredAt = &t
	}
	return domain.ReviewRun{
		ID:          r.ID,
		ReviewID:    r.ReviewID,
		SessionID:   r.SessionID,
		ParentRunID: r.ParentRunID, PanelSnapshot: r.PanelSnapshot, PanelDispatched: r.PanelDispatched,
		BatchID:          r.BatchID,
		Harness:          r.Harness,
		TriggerSource:    r.TriggerSource,
		PRURL:            r.PRURL,
		TargetSHA:        r.TargetSha,
		Status:           r.Status,
		Verdict:          r.Verdict,
		Body:             r.Body,
		GithubReviewID:   r.GithubReviewID,
		CreatedAt:        r.CreatedAt,
		DeliveredAt:      deliveredAt,
		AutoInjectReview: r.AutoInjectReview,
	}
}

// ListCurrentHeadReviewRunsForSession returns AO's review passes against the
// current head commit of each PR the session owns. Passes recorded for an
// earlier head are filtered out in SQL, so callers cannot let a stale run
// decide a derived column.
func (s *Store) ListCurrentHeadReviewRunsForSession(ctx context.Context, id domain.SessionID) ([]domain.CurrentHeadReviewRun, error) {
	rows, err := s.qr.ListCurrentHeadReviewRunsBySession(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list current-head review runs for %s: %w", id, err)
	}
	out := make([]domain.CurrentHeadReviewRun, 0, len(rows))
	for _, r := range rows {
		out = append(out, domain.CurrentHeadReviewRun{
			SessionID:        id,
			Harness:          r.Harness,
			PRURL:            r.PRURL,
			Status:           r.Status,
			Verdict:          r.Verdict,
			ID:               r.ID,
			CreatedAt:        r.CreatedAt,
			FailedAutoRuns:   int(r.FailedAutoRuns),
			AutoRetryBlocked: r.AutoRetryBlocked != 0,
		})
	}
	return out, nil
}

// ListCurrentHeadReviewRunsForSessions batches
// ListCurrentHeadReviewRunsForSession for session-list reads, returning every
// requested session id with an empty slice when the current head has no runs.
func (s *Store) ListCurrentHeadReviewRunsForSessions(ctx context.Context, ids []domain.SessionID) (map[domain.SessionID][]domain.CurrentHeadReviewRun, error) {
	out := make(map[domain.SessionID][]domain.CurrentHeadReviewRun, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	encoded, err := json.Marshal(ids)
	if err != nil {
		return nil, fmt.Errorf("marshal session ids: %w", err)
	}
	rows, err := s.qr.ListCurrentHeadReviewRunsBySessions(ctx, string(encoded))
	if err != nil {
		return nil, fmt.Errorf("list current-head review runs for sessions: %w", err)
	}
	for _, r := range rows {
		out[r.SessionID] = append(out[r.SessionID], domain.CurrentHeadReviewRun{
			SessionID:        r.SessionID,
			Harness:          r.Harness,
			PRURL:            r.PRURL,
			Status:           r.Status,
			Verdict:          r.Verdict,
			ID:               r.ID,
			CreatedAt:        r.CreatedAt,
			FailedAutoRuns:   int(r.FailedAutoRuns),
			AutoRetryBlocked: r.AutoRetryBlocked != 0,
		})
	}
	for _, id := range ids {
		if out[id] == nil {
			out[id] = []domain.CurrentHeadReviewRun{}
		}
	}
	return out, nil
}

// ArchiveReviewsBySession retires surfaces after their controllers are settled.
func (s *Store) ArchiveReviewsBySession(ctx context.Context, workerID domain.SessionID, now time.Time) error {
	_, err := taskWriteUnderLease(ctx, s, workerID, func(ctx context.Context, q *gen.Queries) error { return verifyTaskMutation(ctx, q, workerID) }, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		return struct{}{}, q.ArchiveReviewsBySession(ctx, gen.ArchiveReviewsBySessionParams{SessionID: workerID, UpdatedAt: now})
	})
	return err
}

func decodeReviewConfig(raw string) domain.AgentConfig {
	var config domain.AgentConfig
	_ = json.Unmarshal([]byte(raw), &config)
	return config
}

// CreateReviewPanel atomically saves the complete roster before any member starts.
func (s *Store) CreateReviewPanel(ctx context.Context, mainIDs []string, snapshot string, reviews []domain.Review, runs []domain.ReviewRun) error {
	var owners []domain.SessionID
	for _, row := range reviews {
		owners = append(owners, row.SessionID)
	}
	for _, run := range runs {
		owners = append(owners, run.SessionID)
	}
	for _, id := range mainIDs {
		run, err := s.qr.GetReviewRun(ctx, id)
		if err != nil {
			return err
		}
		owners = append(owners, run.SessionID)
	}
	if len(owners) == 0 {
		return nil
	}
	ctx, release, err := s.acquireTaskPhysicalMany(ctx, owners...)
	if err != nil {
		return err
	}
	defer release()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "create review panel", func(q *gen.Queries) error {
		for _, row := range reviews {
			if err := requireTaskExecution(ctx, q, row.SessionID); err != nil {
				return err
			}
		}
		for _, run := range runs {
			if err := requireTaskExecution(ctx, q, run.SessionID); err != nil {
				return err
			}
		}
		for _, id := range mainIDs {
			run, err := q.GetReviewRun(ctx, id)
			if err != nil {
				return err
			}
			if err := requireTaskExecution(ctx, q, run.SessionID); err != nil {
				return err
			}
			n, err := q.SetReviewPanelSnapshot(ctx, gen.SetReviewPanelSnapshotParams{PanelSnapshot: snapshot, ID: id})
			if err != nil {
				return err
			}
			if n != 1 {
				return fmt.Errorf("main review is no longer running")
			}
		}
		for _, row := range reviews {
			if err := q.UpsertReview(ctx, reviewParams(row)); err != nil {
				return err
			}
		}
		for _, run := range runs {
			if err := q.InsertReviewRun(ctx, reviewRunParams(run)); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClaimReviewPanel records the main reviewer dispatch intent once.
func (s *Store) ClaimReviewPanel(ctx context.Context, id string) (bool, error) {
	run, err := s.qr.GetReviewRun(ctx, id)
	if err != nil {
		return false, err
	}
	return taskExecutionWrite(ctx, s, run.SessionID, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.ClaimReviewPanel(ctx, id)
		return n > 0, err
	})
}

// ListActiveReviewPanels returns panels awaiting a final main reviewer outcome.
func (s *Store) ListActiveReviewPanels(ctx context.Context) ([]domain.ReviewRun, error) {
	rows, err := s.qr.ListActiveReviewPanels(ctx)
	out := make([]domain.ReviewRun, 0, len(rows))
	for _, row := range rows {
		out = append(out, reviewRunFromRow(row))
	}
	return out, err
}

// ReviewQueueSettings reads the owning work item for a lead or shared-checkout child.
func (s *Store) ReviewQueueSettings(ctx context.Context, id domain.SessionID) (domain.WorkQueueSettings, bool, error) {
	item, found, err := s.WorkQueueItemForSession(ctx, id)
	return item.Settings, found, err
}

// ReviewPanelDispatchExists distinguishes an accepted synthesis turn from an
// interrupted claim without replaying a possibly already-published review.
func (s *Store) ReviewPanelDispatchExists(ctx context.Context, reviewID, messageID string) (bool, error) {
	exists, err := s.qr.ReviewPanelDispatchExists(ctx, gen.ReviewPanelDispatchExistsParams{CurrentReviewID: sql.NullString{String: reviewID, Valid: true}, ClientMessageID: messageID})
	return exists, err
}

// RecordReviewPanelDispatch acknowledges synthesis delivery for launch-only
// terminal adapters, whose accepted messages have no Chat turn receipt.
func (s *Store) RecordReviewPanelDispatch(ctx context.Context, batchID, snapshot string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.RecordReviewPanelDispatch(ctx, gen.RecordReviewPanelDispatchParams{PanelSnapshot: snapshot, BatchID: batchID})
}

// SetReviewLaunchConfig records only a successfully launched configuration,
// without overwriting runtime hooks or a newer launch's state.
func (s *Store) SetReviewLaunchConfig(ctx context.Context, id, launchID string, config domain.AgentConfig, now time.Time) (bool, error) {
	row, err := s.qr.GetReviewByID(ctx, id)
	if err != nil {
		return false, err
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return false, err
	}
	return taskExecutionWrite(ctx, s, row.SessionID, func(ctx context.Context, q *gen.Queries) (bool, error) {
		n, err := q.SetReviewLaunchConfig(ctx, gen.SetReviewLaunchConfigParams{ID: id, ReviewerLaunchID: launchID, AgentConfigJson: string(encoded), UpdatedAt: now})
		return n > 0, err
	})
}

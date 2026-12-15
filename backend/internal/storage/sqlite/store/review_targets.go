package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// Extra observation health lives beside the existing PR JSON snapshot. Old
// snapshots decode with no failure; successful observations clear the notice.
type reviewTargetSnapshot struct {
	domain.PullRequest
	ObservationUnavailable bool
	LastAttemptAt          *time.Time
}

func decodeReviewTarget(row gen.ReviewTarget) (domain.ReviewTarget, error) {
	var snapshot reviewTargetSnapshot
	if err := json.Unmarshal([]byte(row.SnapshotJson), &snapshot); err != nil {
		return domain.ReviewTarget{}, err
	}
	target := domain.NewReviewTarget(domain.SessionID(row.TaskID), domain.ProjectID(row.ProjectID), snapshot.PullRequest, row.UpdatedAt)
	target.ObservationUnavailable, target.LastAttemptAt = snapshot.ObservationUnavailable, snapshot.LastAttemptAt
	return target, nil
}

var _ ports.ReviewTargetStore = (*Store)(nil)

func reviewTarget(ctx context.Context, q *gen.Queries, id domain.SessionID) (domain.ReviewTarget, bool, error) {
	row, err := q.GetReviewTarget(ctx, string(id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewTarget{}, false, nil
	}
	if err != nil {
		return domain.ReviewTarget{}, false, err
	}
	target, err := decodeReviewTarget(row)
	return target, err == nil, err
}

// GetReviewTarget reads the independently associated PR snapshot.
func (s *Store) GetReviewTarget(ctx context.Context, id domain.SessionID) (domain.ReviewTarget, bool, error) {
	return reviewTarget(ctx, s.qr, id)
}
func reviewRequest(ctx context.Context, q *gen.Queries, row gen.ReviewRequest) (domain.ReviewRequest, error) {
	req := domain.ReviewRequest{Brief: row.Brief, ID: row.ID, TaskID: domain.SessionID(row.TaskID), RequestID: row.RequestID, TargetSHA: row.TargetSha, Publish: row.Publish, Status: row.State, Error: row.Error, PublicationID: row.PublicationID, PublicationError: row.PublicationError, CreatedAt: row.CreatedAt}
	if err := json.Unmarshal([]byte(row.SnapshotJson), &req.PR); err != nil {
		return req, err
	}
	run, err := q.GetReviewRun(ctx, row.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return req, nil
	}
	if err != nil {
		return req, err
	}
	result := reviewRunFromRow(run)
	req.Result = &result
	req.Status = string(result.Status)
	if result.Status == domain.ReviewRunComplete || result.Status == domain.ReviewRunDelivered {
		req.Status = "completed"
	}
	return req, nil
}

// GetReviewRequest reads one attempt with its native result.
func (s *Store) GetReviewRequest(ctx context.Context, id string) (domain.ReviewRequest, bool, error) {
	row, err := s.qr.GetReviewRequest(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewRequest{}, false, nil
	}
	if err != nil {
		return domain.ReviewRequest{}, false, err
	}
	req, err := reviewRequest(ctx, s.qr, row)
	return req, err == nil, err
}

// GetReviewRequestByKey recovers the saved receipt without observing the provider.
func (s *Store) GetReviewRequestByKey(ctx context.Context, task domain.SessionID, key string) (domain.ReviewRequest, bool, error) {
	row, err := s.qr.GetReviewRequestByKey(ctx, gen.GetReviewRequestByKeyParams{TaskID: string(task), RequestID: key})
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ReviewRequest{}, false, nil
	}
	if err != nil {
		return domain.ReviewRequest{}, false, err
	}
	req, err := reviewRequest(ctx, s.qr, row)
	return req, err == nil, err
}

// SaveReviewRequest atomically records an explicit request without claiming PR ownership.
func (s *Store) SaveReviewRequest(ctx context.Context, target domain.ReviewTarget, key string, publish bool) (domain.ReviewRequest, error) {
	if strings.TrimSpace(key) == "" || len(key) > 200 || target.PR.HeadSHA == "" || target.PR.URL == "" || target.PR.Number < 1 {
		return domain.ReviewRequest{}, domain.ErrTaskRequestConflict
	}
	target.PR.SessionID = "" // A review snapshot must never imply implementation ownership.
	return taskExecutionWrite(ctx, s, target.TaskID, func(ctx context.Context, q *gen.Queries) (domain.ReviewRequest, error) {
		rec, err := q.GetSession(ctx, target.TaskID)
		if err != nil {
			return domain.ReviewRequest{}, err
		}
		if rec.TaskType != string(domain.TaskPRReview) || rec.TaskParentID.Valid || rec.IsTerminated {
			return domain.ReviewRequest{}, domain.ErrTaskTypeIneligible
		}
		if err := requireReviewRequestExecution(ctx, q, target.TaskID); err != nil {
			return domain.ReviewRequest{}, err
		}
		old, err := q.GetReviewRequestByKey(ctx, gen.GetReviewRequestByKeyParams{TaskID: string(target.TaskID), RequestID: key})
		if err == nil {
			req, err := reviewRequest(ctx, q, old)
			if req.PR.URL != target.PR.URL || req.Publish != publish {
				return req, domain.ErrTaskRequestConflict
			}
			return req, err // Exact retry retains the original verified head.
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return domain.ReviewRequest{}, err
		}
		previous, found, err := reviewTarget(ctx, q, target.TaskID)
		if err != nil {
			return domain.ReviewRequest{}, err
		}
		if found && previous.PR.URL != target.PR.URL {
			return domain.ReviewRequest{}, domain.ErrTaskRequestConflict
		}
		rows, err := q.ListReviewRequests(ctx, string(target.TaskID))
		if err != nil {
			return domain.ReviewRequest{}, err
		}
		for _, row := range rows {
			req, err := reviewRequest(ctx, q, row)
			if err != nil {
				return domain.ReviewRequest{}, err
			}
			if req.Status == "pending" || req.Status == "running" {
				return domain.ReviewRequest{}, domain.ErrTaskUnsettled
			}
		}
		now := time.Now().UTC()
		snapshot, err := json.Marshal(target.PR)
		if err != nil {
			return domain.ReviewRequest{}, err
		}
		if !found {
			err = q.InsertReviewTarget(ctx, gen.InsertReviewTargetParams{TaskID: string(target.TaskID), ProjectID: string(target.ProjectID), PRURL: target.PR.URL, Provider: target.PR.Provider, Host: target.PR.Host, Repo: target.PR.Repo, Number: int64(target.PR.Number), SnapshotJson: string(snapshot), UpdatedAt: now})
		} else {
			err = q.UpdateReviewTargetSnapshot(ctx, gen.UpdateReviewTargetSnapshotParams{TaskID: string(target.TaskID), SnapshotJson: string(snapshot), UpdatedAt: now})
		}
		if err != nil {
			return domain.ReviewRequest{}, err
		}
		id := uuid.NewString()
		err = q.InsertReviewRequest(ctx, gen.InsertReviewRequestParams{Brief: rec.Prompt, ID: id, TaskID: string(target.TaskID), RequestID: key, TargetSha: target.PR.HeadSHA, SnapshotJson: string(snapshot), Publish: publish, CreatedAt: now})
		return domain.ReviewRequest{Brief: rec.Prompt, ID: id, TaskID: target.TaskID, RequestID: key, TargetSHA: target.PR.HeadSHA, PR: target.PR, Publish: publish, Status: "pending", CreatedAt: now}, err
	})
}

// ListPendingReviewRequests lists requests that have not acquired a durable run.
func (s *Store) ListPendingReviewRequests(ctx context.Context) ([]domain.ReviewRequest, error) {
	rows, err := s.qr.ListPendingReviewRequests(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ReviewRequest, 0, len(rows))
	for _, row := range rows {
		req, err := reviewRequest(ctx, s.qr, row)
		if err != nil {
			return nil, err
		}
		out = append(out, req)
	}
	return out, nil
}

// FailReviewRequest records a terminal outcome only before a run owns the result.
func (s *Store) FailReviewRequest(ctx context.Context, id, state, message string) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.FailReviewRequest(ctx, gen.FailReviewRequestParams{ID: id, State: state, Error: message})
}
func reviewWorkflow(ctx context.Context, q *gen.Queries, w *domain.TaskWorkflow) error {
	target, found, err := reviewTarget(ctx, q, w.TaskID)
	if err != nil || !found {
		return err
	}
	w.ReviewTarget = &target
	rows, err := q.ListReviewRequests(ctx, string(w.TaskID))
	if err != nil {
		return err
	}
	for _, row := range rows {
		req, err := reviewRequest(ctx, q, row)
		if err != nil {
			return err
		}
		w.ReviewRequests = append(w.ReviewRequests, req)
	}
	return nil
}

func requireReviewRequestExecution(ctx context.Context, q *gen.Queries, id domain.SessionID) error {
	held, err := q.ReviewRequestHeld(ctx, string(id))
	if err != nil {
		return err
	}
	if !held.Valid || held.Bool {
		return domain.ErrTaskUnsettled
	}
	return nil
}

// RecordReviewPublication retains publication evidence while an attempt is running.
func (s *Store) RecordReviewPublication(ctx context.Context, id, publicationID, message string) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.qw.RecordReviewPublication(ctx, gen.RecordReviewPublicationParams{ID: id, PublicationID: publicationID, PublicationError: message})
}

func insertInitialReview(ctx context.Context, q *gen.Queries, rec domain.SessionRecord) error {
	if err := setInitialReviewArchivePreference(ctx, q, rec); err != nil {
		return err
	}
	pr := *rec.InitialReviewPR
	pr.SessionID = ""
	if pr.URL == "" || pr.HeadSHA == "" || pr.Number < 1 {
		return domain.ErrTaskRequestConflict
	}
	snapshot, err := json.Marshal(pr)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if err := q.InsertReviewTarget(ctx, gen.InsertReviewTargetParams{TaskID: string(rec.ID), ProjectID: string(rec.ProjectID), PRURL: pr.URL, Provider: pr.Provider, Host: pr.Host, Repo: pr.Repo, Number: int64(pr.Number), SnapshotJson: string(snapshot), UpdatedAt: now}); err != nil {
		return err
	}
	return q.InsertReviewRequest(ctx, gen.InsertReviewRequestParams{Brief: rec.InitialReviewBrief, ID: uuid.NewString(), TaskID: string(rec.ID), RequestID: "initial", TargetSha: pr.HeadSHA, SnapshotJson: string(snapshot), Publish: rec.InitialReviewPublish, CreatedAt: now})
}

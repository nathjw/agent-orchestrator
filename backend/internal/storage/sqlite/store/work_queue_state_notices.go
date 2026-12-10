package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// GetWorkQueueStateNotice reads the project's durable queue transition and notice.
func (s *Store) GetWorkQueueStateNotice(ctx context.Context, project domain.ProjectID) (domain.WorkQueueStateNotice, bool, error) {
	row, err := s.qr.GetWorkQueueStateNotice(ctx, string(project))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.WorkQueueStateNotice{}, false, nil
	}
	if err != nil {
		return domain.WorkQueueStateNotice{}, false, err
	}
	out := domain.WorkQueueStateNotice{ProjectID: project, Generation: row.Generation, Running: row.Running, Stage: row.Stage, RequestID: row.RequestID, TargetSessionID: domain.SessionID(row.TargetSessionID), Message: row.Message, Published: row.Published}
	err = json.Unmarshal([]byte(row.AffectedJson), &out.Affected)
	return out, err == nil, err
}

// PrepareWorkQueueStateNotice saves notice content if its transition is still current.
func (s *Store) PrepareWorkQueueStateNotice(ctx context.Context, notice domain.WorkQueueStateNotice) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.PrepareWorkQueueStateNotice(ctx, gen.PrepareWorkQueueStateNoticeParams{ProjectID: string(notice.ProjectID), Generation: notice.Generation, Stage: notice.Stage, RequestID: notice.RequestID, TargetSessionID: string(notice.TargetSessionID), Message: notice.Message})
	if err == nil && n != 1 {
		return domain.ErrWorkQueueConflict
	}
	return err
}

// PublishWorkQueueStateNotice marks the matching saved request as published.
func (s *Store) PublishWorkQueueStateNotice(ctx context.Context, project domain.ProjectID, request string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.PublishWorkQueueStateNotice(ctx, gen.PublishWorkQueueStateNoticeParams{ProjectID: string(project), RequestID: request})
}

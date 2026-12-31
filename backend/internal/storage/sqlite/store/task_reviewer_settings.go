package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/workflow"
)

// GetTaskReviewerSettings reads the saved task roster and its primary inheritance flag.
func (s *Store) GetTaskReviewerSettings(ctx context.Context, id domain.SessionID) (domain.TaskReviewerSettings, bool, error) {
	encoded, err := s.qr.GetTaskReviewerSettings(ctx, string(id))
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TaskReviewerSettings{}, false, nil
	}
	if err != nil {
		return domain.TaskReviewerSettings{}, false, err
	}
	var stored struct {
		domain.TaskReviewerSettings
		PrimaryFromSession bool `json:"primaryFromSession"`
	}
	err = json.Unmarshal([]byte(encoded), &stored)
	stored.TaskReviewerSettings.PrimaryFromSession = stored.PrimaryFromSession
	return stored.TaskReviewerSettings, err == nil, err
}

// CheckTaskReviewerPanel identifies an automatic panel from the task's pinned
// graph. When members are supplied, check the proposed roster against that
// graph and its resolved agent selections, independent of catalogue edits.
func (s *Store) CheckTaskReviewerPanel(ctx context.Context, id domain.SessionID, members []domain.TaskReviewer) (bool, error) {
	owner, err := s.WorkflowOwner(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if owner.Executor != "engine" || owner.Root != string(id) {
		return false, nil
	}
	raw, err := s.WorkflowGraph(ctx, owner.Snapshot)
	if err != nil {
		return false, err
	}
	plan, err := workflow.PinnedImplementation(raw, owner.Snapshot, owner.WorkflowRef, false, false)
	if err != nil || len(plan.PanelRoles()) == 0 {
		return false, err
	}
	rec, found, err := s.GetSession(ctx, id)
	if err != nil || !found || !rec.AutoReviewEnabled && !plan.Publisher().Approved() {
		return false, err
	}
	if members != nil {
		if err := s.CheckPanel(ctx, rec.ProjectID, plan, members); err != nil {
			return true, domain.ErrPanelChanged
		}
	}
	return true, nil
}

// SaveTaskReviewerSettings commits preferences and waiting-panel skip decisions
// together. No runtime is changed here; the engine advances the durable barrier
// on its regular sweep.
func (s *Store) SaveTaskReviewerSettings(ctx context.Context, id domain.SessionID, settings domain.TaskReviewerSettings, snapshots map[string]string, skipped []string) error {
	_, err := taskWrite(ctx, s, id, func(ctx context.Context, q *gen.Queries) (struct{}, error) {
		if err := writeTaskReviewers(ctx, q, id, settings); err != nil {
			return struct{}{}, err
		}
		for runID, snapshot := range snapshots {
			if _, err := q.SetReviewPanelSnapshot(ctx, gen.SetReviewPanelSnapshotParams{ID: runID, PanelSnapshot: snapshot}); err != nil {
				return struct{}{}, err
			}
		}
		for _, reviewID := range skipped {
			if err := q.SkipWaitingPanelReports(ctx, reviewID); err != nil {
				return struct{}{}, err
			}
		}
		return struct{}{}, nil
	})
	return err
}

func writeTaskReviewers(ctx context.Context, q *gen.Queries, id domain.SessionID, settings domain.TaskReviewerSettings) error {
	encoded, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	if err := q.SaveTaskReviewerSettings(ctx, gen.SaveTaskReviewerSettingsParams{SessionID: string(id), SettingsJson: string(encoded)}); err != nil {
		return err
	}
	primary := settings.Reviewers[0]
	config, err := marshalAgentConfig(primary.AgentConfig)
	if err != nil {
		return err
	}
	if _, err := q.SetSessionReviewerConfig(ctx, gen.SetSessionReviewerConfigParams{ID: id, ReviewerHarness: primary.Harness, ReviewerAgentConfig: config, UpdatedAt: time.Now()}); err != nil {
		return err
	}
	return nil
}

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

func readAutomationReceipt(ctx context.Context, q *gen.Queries, req domain.AutomationRequest, out any) (bool, error) {
	row, err := q.GetAutomationReceipt(ctx, req.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if row.Fingerprint != req.Fingerprint {
		return false, domain.ErrAutomationRequestConflict
	}
	return true, json.Unmarshal([]byte(row.Response), out)
}

func insertAutomationReceipt(ctx context.Context, q *gen.Queries, req domain.AutomationRequest, response any) error {
	data, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return q.InsertAutomationReceipt(ctx, gen.InsertAutomationReceiptParams{RequestID: req.ID, Fingerprint: req.Fingerprint, Response: string(data)})
}

func automationReceipt(ctx context.Context, q *gen.Queries, req domain.AutomationRequest) (domain.Automation, bool, error) {
	var saved domain.Automation
	found, err := readAutomationReceipt(ctx, q, req, &saved)

	return saved, found, err
}

func (s *Store) AutomationReceipt(ctx context.Context, req domain.AutomationRequest) (domain.Automation, bool, error) {
	return automationReceipt(ctx, s.qr, req)
}

// SaveAutomationWithReceipt commits the exact response with the write. Check again under
// the writer lock so concurrent deliveries cannot both advance a revision.
func (s *Store) SaveAutomationWithReceipt(ctx context.Context, req domain.AutomationRequest, rec domain.Automation, expectedNext *time.Time, unchanged bool) (domain.Automation, bool, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var saved domain.Automation
	var ok bool
	err := s.inTx(ctx, "save automation with receipt", func(q *gen.Queries) error {
		var err error
		saved, ok, err = automationReceipt(ctx, q, req)
		if err != nil || ok {
			return err
		}
		switch {
		case rec.Revision == 0:
			if err = q.InsertAutomation(ctx, automationToInsert(rec)); err != nil {
				return err
			}
			saved, ok = rec, true
			saved.Revision = 1
		case unchanged:
			row, err := q.GetAutomation(ctx, rec.ID)
			if err != nil || row.Revision != rec.Revision {
				return err
			}
			saved, ok = automationFromGen(row), true
		default:
			saved, ok, err = updateAutomation(ctx, q, rec, expectedNext)
			if err != nil || !ok {
				return err
			}
		}
		return insertAutomationReceipt(ctx, q, req, saved)
	})
	return saved, ok, err
}

func (s *Store) RunVersion(ctx context.Context, id domain.AutomationRunID) (domain.AutomationVersion, error) {
	row, err := s.qr.GetRunVersion(ctx, id)
	return automationVersionFromGen(row), err
}

// CaptureAutomationTurn binds the Chat turn receipt and registered
// artifacts to the unique owner before any stop or workspace cleanup.
func (s *Store) CaptureAutomationTurn(ctx context.Context, turn domain.AutomationTurn) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "capture automation turn", func(q *gen.Queries) error {
		run, err := q.GetAutomationRun(ctx, turn.ID)
		if err != nil {
			return err
		}
		if turn.TurnID != "" && turn.TurnID != run.ChatTurnID {
			return domain.ErrSessionChanged
		}
		turn.TurnID = run.ChatTurnID
		rows, err := q.ListSessionArtifacts(ctx, turn.SessionID)
		if err != nil {
			return err
		}
		for _, row := range rows {
			a := row.SessionArtifact
			if a.RegisteredAt.Valid {
				turn.Artifacts = append(turn.Artifacts, domain.AutomationArtifact{ID: a.ID, Path: a.Path})
			}
		}
		data, err := json.Marshal(turn)
		if err != nil {
			return err
		}
		n, err := q.CaptureAutomationTurn(ctx, gen.CaptureAutomationTurnParams{ID: turn.ID, SessionID: &turn.SessionID, TurnResult: string(data), StartedAt: timePtrToNullTime(&turn.StartedAt), UpdatedAt: turn.FinishedAt})
		if err == nil && n != 1 {
			return domain.ErrSessionChanged
		}
		return err
	})
}

func (s *Store) RecordAutomationStage(ctx context.Context, run domain.AutomationRun, stage, message string, final domain.AutomationRunStatus, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.qw.RecordAutomationStage(ctx, gen.RecordAutomationStageParams{ID: run.ID, AttemptCount: run.AttemptCount, Stage: stage, ErrorMessage: nullableString(message), UpdatedAt: now, FinalStatus: final})
	return err
}
func (s *Store) RecoverInvocationClaim(ctx context.Context, run domain.AutomationRun, now time.Time) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.qw.RecoverInvocationClaim(ctx, gen.RecoverInvocationClaimParams{ID: run.ID, AttemptCount: run.AttemptCount, UpdatedAt: now})
	return err
}

func (s *Store) BindAutomationTurn(ctx context.Context, run domain.AutomationRunID, owner domain.SessionID, turn string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	n, err := s.qw.BindAutomationTurn(ctx, gen.BindAutomationTurnParams{RunID: run, OwnerID: owner, TurnID: turn})
	if err == nil && n != 1 {
		return domain.ErrSessionChanged
	}
	return err
}

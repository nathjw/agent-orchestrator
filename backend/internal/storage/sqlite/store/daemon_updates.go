package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func (s *Store) DaemonUpdateSwitchHosts(ctx context.Context) ([]string, error) {
	return s.qr.DaemonUpdateSwitchHosts(ctx)
}

func (s *Store) LoadDaemonUpdate(ctx context.Context, host string) (string, error) {
	state, err := s.qr.GetDaemonUpdate(ctx, host)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return state, err
}

func (s *Store) DaemonUpdateRequest(ctx context.Context, host, id string) (string, error) {
	fingerprint, err := s.qr.GetDaemonUpdateRequest(ctx, gen.GetDaemonUpdateRequestParams{HostID: host, RequestID: id})
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return fingerprint, err
}

func (s *Store) SaveDaemonUpdate(ctx context.Context, host, state, id, fingerprint string) error {
	if err := s.writeMu.LockContext(ctx); err != nil {
		return err
	}
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "save daemon update", func(q *gen.Queries) error {
		if err := q.SaveDaemonUpdate(ctx, gen.SaveDaemonUpdateParams{HostID: host, StateJson: state}); err != nil || id == "" {
			return err
		}
		return q.RecordDaemonUpdateRequest(ctx, gen.RecordDaemonUpdateRequestParams{HostID: host, RequestID: id, Fingerprint: fingerprint})
	})
}

func (s *Store) DaemonUpdateBlocker(ctx context.Context) (string, error) {
	return s.qr.DaemonUpdateBlocker(ctx)
}
func (s *Store) DaemonUpdateTerminals(ctx context.Context) ([]string, error) {
	rows, err := s.qr.DaemonUpdateTerminals(ctx)
	if err != nil {
		return nil, err
	}
	var handles []string
	for _, row := range rows {
		if row.Missing != 0 {
			handles = append(handles, ports.MissingRuntimeHandles(row.HandleID)...)
		} else {
			handles = append(handles, row.HandleID)
		}
	}
	return handles, nil
}
func (s *Store) DaemonUpdateChatOwners(ctx context.Context) ([]domain.SessionID, error) {
	return s.qr.DaemonUpdateChatOwners(ctx)
}

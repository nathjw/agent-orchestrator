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
	rows, err := s.DaemonUpdateBlockers(ctx)
	return domain.UpdateReason(rows), err
}

func (s *Store) DaemonUpdateBlockers(ctx context.Context) ([]domain.UpdateBlocker, error) {
	rows, err := s.qr.DaemonUpdateBlockers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]domain.UpdateBlocker, 0, len(rows))
	for _, r := range rows {
		kind := r.Kind
		if kind == "coordination" && r.Item != "" {
			kind = "queue-attention"
		}
		out = append(out, domain.UpdateBlocker{Kind: kind, ID: r.RecordID, State: r.Phase, ProjectID: r.Project, SessionID: r.OwnerID,
			SessionState: r.Activity, Terminated: r.Terminated != 0, Lifecycle: r.Lifecycle, ReviewID: r.Rid, ReviewerState: r.Reviewer,
			Harness: r.Agent, TurnID: r.Tid, TurnState: r.TurnState, ItemID: r.Item, ItemState: r.ItemState, Omitted: r.Omitted})
	}
	return out, nil
}

func (s *Store) DaemonUpdateTerminals(ctx context.Context) (map[string]domain.UpdateBlocker, error) {
	rows, err := s.qr.DaemonUpdateTerminals(ctx)
	if err != nil {
		return nil, err
	}
	terminals := make(map[string]domain.UpdateBlocker, len(rows))
	for _, r := range rows {
		ids := []string{r.HandleID}
		if r.Missing != 0 {
			ids = ports.MissingRuntimeHandles(r.HandleID)
		}
		for _, id := range ids {
			b := domain.UpdateBlocker{ID: id, SessionID: r.Sid, ReviewID: r.Rid, Harness: r.Agent, ProjectID: r.Project,
				SessionState: r.Activity, Terminated: r.Terminated != 0, Lifecycle: r.Lifecycle, ReviewerState: r.Reviewer}
			terminals[id] = b
		}
	}
	return terminals, nil
}

func (s *Store) DaemonUpdateChatOwners(ctx context.Context) (domain.UpdateOwners, error) {
	rows, err := s.qr.DaemonUpdateChatOwners(ctx)
	if err != nil {
		return nil, err
	}
	owners := make(domain.UpdateOwners, len(rows))
	for _, r := range rows {
		owner := domain.SessionConversationOwner(r.Sid)
		if r.Rid != "" {
			owner = domain.ReviewConversationOwner(r.Rid)
		}
		b := domain.UpdateBlocker{SessionID: string(r.Sid), ReviewID: r.Rid, Harness: string(r.Harness), SessionState: string(r.ActivityState),
			Terminated: r.IsTerminated, Lifecycle: r.Lifecycle, ReviewerState: r.Reviewer}
		if r.Project != nil {
			b.ProjectID = string(*r.Project)
		}
		owners[owner] = b
	}
	return owners, nil
}

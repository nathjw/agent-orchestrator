package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/caller"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func encodeDraftGrant(g *domain.AutomationDraftGrant) string {
	if g == nil {
		return ""
	}
	data, _ := json.Marshal(g)
	return string(data)
}

func decodeDraftGrant(raw string) *domain.AutomationDraftGrant {
	var g domain.AutomationDraftGrant
	if raw == "" || json.Unmarshal([]byte(raw), &g) != nil {
		return nil
	}
	return &g
}

// Discovery only. The assigned Chat turn may not exist at launch yet.
func (s *Store) AutomationDraftOffered(ctx context.Context, host string, id domain.AutomationRunID) *domain.AutomationDraftGrant {
	v, err := s.RunVersion(ctx, id)
	if err != nil || !s.draftOffered(ctx, host, v) {
		return nil
	}
	run, found, err := s.GetAutomationRun(ctx, id)
	if err != nil || !found || run.Revision == nil || *run.Revision != v.Revision {
		return nil
	}
	return v.DraftGrant.ForRun(run)
}

func (s *Store) draftOffered(ctx context.Context, host string, v domain.AutomationVersion) bool {
	g := v.DraftGrant
	if !g.Allows(host, v.Target, v.ProjectID, time.Now()) {
		return false
	}
	a, found, err := s.GetAutomation(ctx, v.AutomationID)
	if err != nil || !found || !a.Enabled || a.ArchivedAt != nil || a.Revision != v.Revision {
		return false
	}
	project, found, err := s.GetProject(ctx, string(g.ProjectID))
	if err != nil || !found || !project.ArchivedAt.IsZero() {
		return false
	}
	lanes, err := s.ListWorkQueueLanes(ctx, g.ProjectID)
	if err != nil {
		return false
	}
	for _, lane := range lanes {
		if lane.ID == g.LaneID {
			return true
		}
	}
	return false
}

func activeDraftGrant(ctx context.Context, q *gen.Queries, host string, project domain.ProjectID, lane string, now time.Time) (*domain.AutomationDraftGrant, gen.ActiveAutomationDraftRow, error) {
	actor := caller.AgentSession(ctx)
	r, err := q.ActiveAutomationDraft(ctx, gen.ActiveAutomationDraftParams{Actor: domain.SessionID(actor), Destination: string(project), Lane: lane, Now: sql.NullTime{Time: now, Valid: true}})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, r, err
	}
	g := decodeDraftGrant(r.DraftGrant)
	if !g.Allows(host, r.Target, domain.ProjectID(r.ProjectID), now) || g.ProjectID != project || g.LaneID != lane ||
		!caller.AutomationScopeMatches(ctx, actor, r.ProjectID, r.CreatedAt.UTC().Format(time.RFC3339Nano), string(r.ID)) || caller.From(ctx) != "" && caller.From(ctx) != actor {
		return nil, r, domain.ErrAutomationDraftDenied
	}
	return g, r, nil
}

// Check before dispatch (including cached broker replies). Repeat in the
// insert transaction so a stop, edit or expiry cannot race the write.
func (s *Store) AutomationDraftGrant(ctx context.Context, host string, project domain.ProjectID, lane string) (*domain.AutomationDraftGrant, error) {
	g, _, err := activeDraftGrant(ctx, s.qr, host, project, lane, time.Now().UTC())
	return g, err
}

func draftReceipt(r gen.AutomationDraftReceipt) domain.AutomationDraftReceipt {
	result := domain.AutomationDraftReceipt{ItemRevision: domain.AutomationDraftCreationRevision, HostID: r.HostID, AutomationID: domain.AutomationID(r.AutomationID), Revision: r.Revision, OriginalRunID: domain.AutomationRunID(r.OriginalRunID), RunID: domain.AutomationRunID(r.RunID), SessionID: domain.SessionID(r.SessionID), ProjectID: domain.ProjectID(r.ProjectID), LaneID: r.LaneID, RequestID: r.RequestID, ItemID: r.ItemID, CreatedAt: r.CreatedAt}
	result.Link = result.ItemLink()
	return result
}

func (s *Store) ListAutomationDraftReceipts(ctx context.Context, id domain.AutomationRunID) ([]domain.AutomationDraftReceipt, error) {
	rows, err := s.qr.ListAutomationDraftReceipts(ctx, string(id))
	if err != nil {
		return nil, err
	}
	out := make([]domain.AutomationDraftReceipt, 0, len(rows))
	for _, r := range rows {
		receipt := draftReceipt(r.AutomationDraftReceipt)
		receipt.MarkedPendingAt = queueTime(r.MarkedPendingAt)
		receipt.ChangedDraftRefusedAt = queueTime(r.ChangedDraftRefusedAt)
		out = append(out, receipt)
	}
	return out, nil
}

// Reserve the immutable receipt before the item, in the same transaction.
// Never read back mutable project data on replay, including after deletion.
func reserveAutomationDraft(ctx context.Context, q *gen.Queries, host, request string, item *domain.WorkQueueItem) (bool, error) {
	now := time.Now().UTC()
	g, r, err := activeDraftGrant(ctx, q, host, item.ProjectID, item.LaneID, now)
	if err != nil {
		return false, err
	}
	if !item.Draft || item.RaisedByAgent == nil || string(item.RaisedByAgent.SessionID) != caller.AgentSession(ctx) || item.RaisedByAgent.RunID != r.ID ||
		!reflect.DeepEqual(item.Settings, g.Settings()) || item.Parallelisable || item.TaskGroupChange != nil ||
		len(item.DependencyIDs) > 0 || len(item.Attachments) > 0 || item.CreationHash == "" {
		return false, domain.ErrAutomationDraftDenied
	}
	root := r.ID
	if r.RetryOf.Valid {
		var retry domain.AutomationRetry
		if json.Unmarshal([]byte(r.RetryContext), &retry) != nil || retry.OriginalRunID == "" {
			return false, domain.ErrAutomationDraftDenied
		}
		root = retry.OriginalRunID
	}
	existing, err := q.FindAutomationDraft(ctx, gen.FindAutomationDraftParams{OriginalRunID: string(root), RequestID: request, Fingerprint: item.CreationHash})
	if err != nil {
		return false, err
	}
	if len(existing) > 0 {
		row := existing[0]
		if len(existing) != 1 || row.HostID != host || row.AutomationID != string(r.AutomationID) || row.ProjectID != string(item.ProjectID) || row.LaneID != item.LaneID || row.Fingerprint != item.CreationHash {
			return false, domain.ErrWorkQueueConflict
		}
		// A matching proposal can arrive under another request ID. Bind
		// that ID to this receipt without charging a second draft.
		if row.RequestID != request {
			if err := q.BindAutomationDraftAlias(ctx, gen.BindAutomationDraftAliasParams{
				OriginalRunID: string(root), RequestID: request, ItemID: row.ItemID,
			}); err != nil {
				return false, err
			}
		}
		receipt := draftReceipt(row)
		*item = domain.WorkQueueItem{ID: row.ItemID, Draft: true, DraftReceipt: &receipt}
		return true, nil
	}
	volume, err := q.AutomationDraftVolume(ctx, gen.AutomationDraftVolumeParams{OriginalRunID: string(root), AutomationID: string(r.AutomationID), CreatedAt: now.Add(-24 * time.Hour)})
	if err != nil {
		return false, err
	}
	if volume.Occurrence >= g.MaxDrafts || volume.Recent >= 50 {
		return false, domain.ErrAutomationDraftLimit
	}
	row := gen.AutomationDraftReceipt{HostID: host, AutomationID: string(r.AutomationID), Revision: r.Revision, OriginalRunID: string(root), RunID: string(r.ID), SessionID: caller.AgentSession(ctx), ProjectID: string(item.ProjectID), LaneID: item.LaneID, RequestID: request, Fingerprint: item.CreationHash, ItemID: item.ID, CreatedAt: now}
	if err := q.InsertAutomationDraftReceipt(ctx, gen.InsertAutomationDraftReceiptParams(row)); err != nil {
		return false, err
	}
	receipt := draftReceipt(row)
	item.DraftReceipt = &receipt
	return false, nil
}

// Check at broker entry (including cached responses), before reading the
// draft, and again with the writer held. Never trust the CLI discovery hint.
func (s *Store) AutomationPendingReceipt(ctx context.Context, host string, project domain.ProjectID, id string) (domain.AutomationDraftReceipt, error) {
	receipt, _, err := activePendingReceipt(ctx, s.qr, host, project, id)
	return receipt, err
}

func activePendingReceipt(ctx context.Context, q *gen.Queries, host string, project domain.ProjectID, id string) (domain.AutomationDraftReceipt, *domain.AutomationDraftGrant, error) {
	var empty domain.AutomationDraftReceipt
	row, err := q.GetAutomationDraftReceipt(ctx, gen.GetAutomationDraftReceiptParams{ItemID: id, SessionID: caller.AgentSession(ctx), ProjectID: string(project)})
	if errors.Is(err, sql.ErrNoRows) {
		return empty, nil, domain.ErrAutomationDraftDenied
	}
	if err != nil {
		return empty, nil, err
	}
	d := row.AutomationDraftReceipt
	g, r, err := activeDraftGrant(ctx, q, host, project, d.LaneID, time.Now().UTC())
	if err != nil {
		return empty, nil, err
	}
	if d.HostID != host || d.RunID != string(r.ID) || d.AutomationID != string(r.AutomationID) || d.Revision != r.Revision {
		return empty, nil, domain.ErrAutomationDraftDenied
	}
	run := domain.AutomationRun{ReleasedFrom: nullInt64Ptr(r.ReleasedFrom)}
	if r.MarkPendingOverride.Valid {
		run.MarkPendingOverride = &r.MarkPendingOverride.Bool
	}
	if r.EventInput != "" && (json.Unmarshal([]byte(r.EventInput), &run.Event) != nil || run.Event == nil) {
		return empty, nil, domain.ErrAutomationDraftDenied
	}
	g = g.ForRun(run)
	if !g.MarkPending {
		return empty, nil, domain.ErrAutomationDraftDenied
	}
	receipt := draftReceipt(d)
	receipt.MarkedPendingAt = queueTime(row.MarkedPendingAt)
	return receipt, g, nil
}

// Record only a real promotion attempt, after authenticating the creator.
// The SQL also checks that the item is still a revised draft.
func (s *Store) RecordChangedDraftRefusal(ctx context.Context, host string, project domain.ProjectID, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.inTx(ctx, "record changed draft refusal", func(q *gen.Queries) error {
		receipt, _, err := activePendingReceipt(ctx, q, host, project, id)
		if err != nil || receipt.MarkedPendingAt != nil {
			return err
		}
		return q.RecordChangedDraftRefusal(ctx, gen.RecordChangedDraftRefusalParams{
			CreatedAt: time.Now().UTC(), ItemID: id, SessionID: string(receipt.SessionID), RunID: string(receipt.RunID),
		})
	})
}

func (s *Store) TransitionAutomationDraft(ctx context.Context, item *domain.WorkQueueItem, actor domain.SessionID, host string) error {
	if !caller.HasAutomationScope(ctx) || host == "" || actor == "" || string(actor) != caller.AgentSession(ctx) ||
		item.Revision != domain.AutomationDraftCreationRevision || item.Draft {
		return domain.ErrAutomationDraftDenied
	}
	return s.editWorkQueueItem(ctx, item, actor, true, host)
}

func checkAutomationDraft(ctx context.Context, q *gen.Queries, old gen.WorkQueueItem, item *domain.WorkQueueItem, g *domain.AutomationDraftGrant) error {
	d := item.DraftReceipt
	settings, err := json.Marshal(g.Settings())
	if err != nil {
		return err
	}
	if old.RaisedBySessionID != string(d.SessionID) || old.RaisedByRunID != string(d.RunID) ||
		old.LaneID != d.LaneID || item.LaneID != d.LaneID || old.SettingsJson != string(settings) ||
		!reflect.DeepEqual(item.Settings, g.Settings()) || item.WorkflowReaderKey != "" ||
		old.CreationHash != domain.AutomationDraftFingerprint(d.ProjectID, d.LaneID, old.Title, old.Prompt, old.Category) ||
		item.Title != old.Title || item.Prompt != old.Prompt || item.Category != old.Category ||
		len(item.DependencyIDs) != 0 || len(item.Attachments) != 0 || item.TaskGroupChange != nil || item.Parallelisable {
		return domain.ErrAutomationDraftDenied
	}
	// The creation receipt has already consumed one slot. Promotions are
	// one-to-one with receipts and share the occurrence and rolling limits.
	now := time.Now().UTC()
	volume, err := q.AutomationDraftVolume(ctx, gen.AutomationDraftVolumeParams{OriginalRunID: string(d.OriginalRunID), AutomationID: string(d.AutomationID), CreatedAt: now.Add(-24 * time.Hour)})
	if err != nil {
		return err
	}
	if volume.Occurrence > g.MaxDrafts || volume.Recent > 50 || !g.ExpiresAt.After(now) {
		return domain.ErrAutomationDraftDenied
	}
	return nil
}

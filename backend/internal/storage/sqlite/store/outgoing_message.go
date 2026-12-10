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

// NativeOutgoingState reads an existing native attempt before interface selection.
// It never reserves a new attempt or changes a stored acceptance fact.
func (s *Store) NativeOutgoingState(ctx context.Context, target domain.SessionID, deliveryID, text string, metadata *domain.MessageMetadata) (string, string, error) {
	old, err := s.qr.OutgoingActivityByID(ctx, domain.OutgoingDeliveryActivityID(target, deliveryID))
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	var detail domain.OutgoingMessageDetail
	if err := json.Unmarshal([]byte(old.DetailJson), &detail); err != nil {
		return "", "", err
	}
	if detail.DeliveryMode != "native" {
		return "", "", nil
	}
	if !sameOutgoingRequest(detail, text, metadata) {
		return "", "", domain.ErrClientMessageConflict
	}
	return detail.State, detail.RuntimeLaunchID, nil
}

func sameOutgoingRequest(d domain.OutgoingMessageDetail, text string, metadata *domain.MessageMetadata) bool {
	return metadata != nil && metadata.Sender != nil && d.MessageMetadata != nil && d.MessageMetadata.Sender != nil &&
		d.Text == text && d.MessageMetadata.Sender.SessionID == metadata.Sender.SessionID &&
		d.MessageMetadata.Intent == metadata.Intent && d.MessageMetadata.Summary == metadata.Summary
}

// ReserveNativeOutgoing persists the sender's exact conversation and source
// envelope before native I/O. Existing unresolved identities never redispatch.
func (s *Store) ReserveNativeOutgoing(ctx context.Context, target domain.SessionID, deliveryID, launch, text string, metadata *domain.MessageMetadata, at time.Time) (string, error) {
	if metadata == nil || metadata.Sender == nil || metadata.Emitter.Kind != "session" {
		return "", nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	id := domain.OutgoingDeliveryActivityID(target, deliveryID)
	var state string
	err := s.inTx(ctx, "reserve native outgoing", func(q *gen.Queries) error {
		old, err := q.OutgoingActivityByID(ctx, id)
		if err == nil {
			var d domain.OutgoingMessageDetail
			if err := json.Unmarshal([]byte(old.DetailJson), &d); err != nil {
				return err
			}
			if !sameOutgoingRequest(d, text, metadata) {
				return domain.ErrClientMessageConflict
			}
			state = d.State
			if state == "pending" || state == "failed" {
				// Pending outbox intake has not attempted provider I/O; a definite rejection
				// is also safe to retry. Preserve the first sender/recipient snapshots.
				d.State = "unconfirmed"
				d.DeliveryMode = "native"
				d.RuntimeLaunchID = launch
				d.Diagnostic = ""
				raw, err := json.Marshal(d)
				if err != nil {
					return err
				}
				if err := q.SettleConversationActivity(ctx, gen.SettleConversationActivityParams{ConversationID: old.ConversationID, ProviderItemID: old.ProviderItemID, Status: domain.ActivityStatusPending, Summary: old.Summary, DetailJson: string(raw), UpdatedAt: at}); err != nil {
					return err
				}
				state = ""
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		owner := metadata.Sender.SessionID
		c, err := q.SelectConversationBySession(ctx, &owner)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		d := domain.OutgoingMessageDetail{Version: 1, Action: "message.outgoing", SourceKind: "native_send", SourceID: deliveryID, MessageMetadata: metadata, Text: text, DeliveryMode: "native", State: "unconfirmed", RuntimeLaunchID: launch}
		raw, err := json.Marshal(d)
		if err != nil {
			return err
		}
		sequence, err := q.NextConversationSequence(ctx, gen.NextConversationSequenceParams{ID: c.ID, UpdatedAt: at})
		if err != nil {
			return err
		}
		return q.InsertConversationActivity(ctx, gen.InsertConversationActivityParams{ID: id, ConversationID: c.ID, Sequence: sequence, Kind: domain.ActivityKindAOAction, Status: domain.ActivityStatusPending, Summary: "Outgoing message", DetailJson: string(raw), ProviderItemID: id, CreatedAt: at, UpdatedAt: at})
	})
	return state, err
}

// FailNativeOutgoing records a failed or unconfirmed native attempt without inventing acceptance.
func (s *Store) FailNativeOutgoing(ctx context.Context, target domain.SessionID, deliveryID, state, diagnostic string, at time.Time) error {
	if state != "failed" && state != "unconfirmed" {
		return fmt.Errorf("invalid outgoing attempt state %q", state)
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.qw.FailOutgoingNativeAttempt(ctx, gen.FailOutgoingNativeAttemptParams{ID: domain.OutgoingDeliveryActivityID(target, deliveryID), State: state, Diagnostic: domain.BoundCoordinationText(diagnostic, 1000), At: at})
}

func acceptNativeOutgoing(ctx context.Context, q *gen.Queries, target domain.SessionID, launch, deliveryID string, at time.Time) error {
	if deliveryID == "" {
		return nil
	}
	return q.AcceptOutgoingNativeAttempt(ctx, gen.AcceptOutgoingNativeAttemptParams{ID: domain.OutgoingDeliveryActivityID(target, deliveryID), Launch: launch, AcceptedAt: at.UTC().Format(time.RFC3339Nano), At: at})
}

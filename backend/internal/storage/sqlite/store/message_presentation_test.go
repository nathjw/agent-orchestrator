package store

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

func TestMessageDeliveryEvidence(t *testing.T) {
	queued := time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)
	accepted := queued.Add(time.Minute)
	nt := func(t time.Time) sql.NullTime { return sql.NullTime{Time: t, Valid: true} }
	for _, tc := range []struct {
		name      string
		facts     gen.SelectMessageDeliveryEvidenceRow
		state     string
		processed bool
	}{
		{"idle queue", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateQueued}, "queued", false},
		{"active queue", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateQueued, StartedAt: nt(accepted)}, "queued", false},
		{"callback after original completion", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateQueued, CompletedAt: nt(accepted)}, "queued", false},
		{"local start is not admission", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateRunning, StartedAt: nt(accepted)}, "unconfirmed", false},
		{"failure may have crossed provider", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateFailed}, "unconfirmed", false},
		{"cancelled queue", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateCancelled}, "cancelled", false},
		{"accepted then interrupted", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateInterrupted, AcceptedAt: nt(accepted)}, "processed", true},
		{"completed source without receipt", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateCompleted, CompletedAt: nt(accepted)}, "unconfirmed", false},
		{"drained into later prompt", gen.SelectMessageDeliveryEvidenceRow{State: domain.TurnStateCompleted, PromotedToTurnID: sql.NullString{String: "carrier", Valid: true}, AcceptedAt: nt(accepted)}, "processed", true},
		{"accepted steer", gen.SelectMessageDeliveryEvidenceRow{BatchDeliverySteerID: "steer", SteerSettledAt: nt(accepted)}, "processed", true},
		{"unkeyed steer activity", gen.SelectMessageDeliveryEvidenceRow{BatchDeliverySteerID: "steer", SteerAcceptedAt: nt(accepted)}, "processed", true},
		{"missing steer never uses carrier receipt", gen.SelectMessageDeliveryEvidenceRow{BatchDeliverySteerID: "missing", AcceptedAt: nt(accepted)}, "unconfirmed", false},
		{"missing native facts", gen.SelectMessageDeliveryEvidenceRow{}, "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.facts.RequestedAt = queued
			got := messageDelivery(tc.facts)
			if got.State != tc.state || (got.ProcessedAt != nil) != tc.processed || got.QueuedAt == nil || !got.QueuedAt.Equal(queued) {
				t.Fatalf("delivery = %+v", got)
			}
			if tc.processed && !got.ProcessedAt.Equal(accepted) {
				t.Fatalf("wrong receipt time: %+v", got)
			}
		})
	}
}

func TestActivityPresentationEvidence(t *testing.T) {
	at := time.Date(2026, 11, 29, 1, 0, 0, 123000000, time.UTC)
	meta := domain.NewMessageMetadata(domain.MessageSourceAgent, "source", domain.MessagePurpose{Intent: domain.MessageIntentGuidance}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})
	for _, tc := range []struct{ name, state, stamp, want string }{
		{"confirmed", "sent", at.Format(time.RFC3339Nano), "sent"},
		{"sqlite confirmed", "sent", at.Format("2006-01-02 15:04:05.999999999-07:00"), "sent"},
		{"sqlite Go time", "sent", at.String(), "sent"},
		{"sqlite monotonic", "sent", at.String() + " m=+123.456", "sent"},
		{"missing timestamp", "sent", "", "unconfirmed"},
		{"malformed timestamp", "sent", "yesterday", "unconfirmed"},
		{"failed", "failed", at.Format(time.RFC3339Nano), "failed"},
		{"unknown future state", "future", at.Format(time.RFC3339Nano), "unknown"},
		{"uncertain", "unconfirmed", at.Format(time.RFC3339Nano), "unconfirmed"},
		{"outbox pending", "pending", "", "unconfirmed"},
		{"passive outgoing", "recorded", at.Format(time.RFC3339Nano), "recorded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(map[string]any{"version": 1, "action": "message.outgoing", "state": tc.state, "acceptedAt": tc.stamp, "recordedAt": tc.stamp, "messageMetadata": meta})
			p := activityPresentation(domain.ConversationActivity{ID: "a", Kind: domain.ActivityKindAOAction, Detail: raw, CreatedAt: at})
			if p == nil || p.Direction != "outgoing" || p.Delivery.State != tc.want || p.Delivery.ProcessedAt != nil || p.Delivery.QueuedAt != nil {
				t.Fatalf("projection: %+v", p)
			}
			if tc.want == "sent" && (p.Delivery.SentAt == nil || !p.Delivery.SentAt.Equal(at)) {
				t.Fatalf("sent time: %+v", p.Delivery)
			}
		})
	}
	for _, event := range []string{"agent.progress", "steer"} {
		raw, _ := json.Marshal(map[string]any{"event": event, "messageMetadata": meta})
		p := activityPresentation(domain.ConversationActivity{ID: "a", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: raw, CreatedAt: at})
		if p == nil || p.Direction != "incoming" {
			t.Fatal(p)
		}
		if event == "agent.progress" && (p.Delivery.State != "recorded" || p.Delivery.ProcessedAt != nil || p.Delivery.RecordedAt == nil) {
			t.Fatal(p)
		}
		if event == "steer" && (p.Delivery.State != "processed" || p.Delivery.ProcessedAt == nil) {
			t.Fatal(p)
		}
	}
	meta.Version = 2
	raw, _ := json.Marshal(map[string]any{"event": "steer", "messageMetadata": meta})
	if p := activityPresentation(domain.ConversationActivity{Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: raw}); p != nil {
		t.Fatal("classified future contract", p)
	}
}

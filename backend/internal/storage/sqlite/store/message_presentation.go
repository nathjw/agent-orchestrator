package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
)

// RecordConversationInputReceipt records an eager provider's successful input
// admission. BindTurnToProvider and deferred/local starts deliberately do not.
func (s *Store) RecordConversationInputReceipt(ctx context.Context, turnID, providerTurnID string, at time.Time) error {
	q, unlock := s.conversationWriter(ctx)
	defer unlock()
	return q.RecordConversationInputReceipt(ctx, gen.RecordConversationInputReceiptParams{TurnID: turnID, ProviderTurnID: providerTurnID, AcceptedAt: at})
}

func (s *Store) RecordDeferredInputReceipt(ctx context.Context, conversationID, providerTurnID string, at time.Time) error {
	q, unlock := s.conversationWriter(ctx)
	defer unlock()
	return q.RecordDeferredInputReceipt(ctx, gen.RecordDeferredInputReceiptParams{
		ConversationID: conversationID, ProviderTurnID: providerTurnID, AcceptedAt: at,
	})
}

// projectMessages adds at most three indexed batch reads to a bounded timeline page.
// It uses only the page's source IDs, never current names or live controllers.
func (s *Store) projectMessages(ctx context.Context, snapshot *ConversationSnapshot) error {
	var messageIDs, activityIDs []string
	for i := range snapshot.Messages {
		m := &snapshot.Messages[i]
		if m.Role != domain.MessageRoleUser || m.AuthoredByUser || !knownMessageMetadata(m.MessageMetadata) {
			continue
		}
		m.Presentation = presentation(m.MessageMetadata, "incoming", "conversation_message", m.ID, "text")
		m.Presentation.Content = &domain.MessagePresentationReference{Kind: "conversation_message", ID: m.ID, Field: "content"}
		protectHumanReportContent(m.Presentation, m.Origin)
		messageIDs = append(messageIDs, m.ID)
	}
	for i := range snapshot.Activities {
		a := &snapshot.Activities[i]
		a.Presentation = activityPresentation(*a)
		if a.Presentation != nil && a.Presentation.Delivery.Evidence == "accepted_steer_activity" {
			activityIDs = append(activityIDs, a.ID)
		}
	}
	if len(messageIDs) > 0 {
		raw, _ := json.Marshal(messageIDs)
		facts, err := s.qr.SelectMessageDeliveryEvidence(ctx, gen.SelectMessageDeliveryEvidenceParams{ConversationID: snapshot.Conversation.ID, MessageIds: string(raw)})
		if err != nil {
			return err
		}
		byID := make(map[string]domain.MessageDelivery, len(facts))
		for _, f := range facts {
			byID[f.ID] = messageDelivery(f)
		}
		for i := range snapshot.Messages {
			m := &snapshot.Messages[i]
			if m.Presentation != nil {
				if d, ok := byID[m.ID]; ok {
					m.Presentation.Delivery = d
				}
			}
		}
	}
	if len(activityIDs) > 0 {
		raw, _ := json.Marshal(activityIDs)
		facts, err := s.qr.SelectActivitySteerEvidence(ctx, gen.SelectActivitySteerEvidenceParams{ConversationID: snapshot.Conversation.ID, ActivityIds: string(raw)})
		if err != nil {
			return err
		}
		byID := make(map[string]gen.SelectActivitySteerEvidenceRow, len(facts))
		for _, f := range facts {
			byID[f.ActivityID] = f
		}
		for i := range snapshot.Activities {
			a := &snapshot.Activities[i]
			if a.Presentation == nil {
				continue
			}
			if f, ok := byID[a.ID]; ok {
				d := &a.Presentation.Delivery
				d.QueuedAt = nullTimePointer(f.CreatedAt)
				if f.SourceQueuedAt.Valid {
					d.QueuedAt = nullTimePointer(f.SourceQueuedAt)
				}
				switch f.State.String {
				case "": // Unkeyed/promoted activity itself records accepted delivery.
				case "accepted":
					d.State, d.ProcessedAt, d.Evidence = "processed", nullTimePointer(f.SettledAt), "steer_receipt"
				case "rejected":
					d.State, d.ProcessedAt, d.Evidence = "failed", nil, "steer_receipt"
				default:
					d.State, d.ProcessedAt, d.Evidence = "unconfirmed", nil, "steer_reservation"
				}
			}
		}
	}
	return s.projectReportSources(ctx, snapshot)
}

func knownMessageMetadata(m *domain.MessageMetadata) bool {
	if m == nil || m.Version != 1 {
		return false
	}
	switch m.SourceKind {
	case domain.MessageSourceAgent, domain.MessageSourceProgress, domain.MessageSourceReport, domain.MessageSourceResult, domain.MessageSourceQueue, domain.MessageSourcePause, domain.MessageSourceJoin:
		return true
	}
	return false
}

func presentation(m *domain.MessageMetadata, direction, kind, id, field string) *domain.MessagePresentation {
	return &domain.MessagePresentation{Version: 1, Direction: direction, Metadata: m,
		Source:   domain.MessagePresentationReference{Kind: kind, ID: id},
		Text:     domain.MessagePresentationReference{Kind: kind, ID: id, Field: field},
		Delivery: domain.MessageDelivery{State: "unknown"}}
}

// Report envelopes on human carriers describe only the embedded reports, even
// when promotion replaces the source message with an accepted steer activity.
func protectHumanReportContent(p *domain.MessagePresentation, origin domain.MessageOrigin) {
	if origin == domain.MessageOriginHuman && (p.Metadata.SourceKind == domain.MessageSourceReport || len(p.Metadata.Sources) > 0) {
		p.Embedded = true
		p.ReportsTruncated = len(presentationReportIDs(p.Metadata)) == 0
		p.Text.Field = "presentation.reports"
		p.Content = nil
	}
}

func messageDelivery(f gen.SelectMessageDeliveryEvidenceRow) domain.MessageDelivery {
	d := domain.MessageDelivery{State: "unknown", QueuedAt: timePointer(f.QueuedAt), CarrierTurnID: f.PromotedToTurnID.String, SteerActivityID: f.BatchDeliverySteerID}
	if f.BatchDeliverySteerID != "" {
		if f.SteerSettledAt.Valid {
			d.State, d.ProcessedAt, d.Evidence = "processed", nullTimePointer(f.SteerSettledAt), "steer_receipt"
			return d
		}
		if f.SteerAcceptedAt.Valid {
			d.State, d.ProcessedAt, d.Evidence = "processed", nullTimePointer(f.SteerAcceptedAt), "accepted_steer_activity"
			return d
		}
		d.State = "unconfirmed"
		return d
	}
	if f.AcceptedAt.Valid {
		d.State, d.ProcessedAt, d.Evidence = "processed", nullTimePointer(f.AcceptedAt), "provider_input_receipt"
		return d
	}
	if f.InputPending != 0 {
		d.State, d.Evidence = "unconfirmed", "provider_input_pending"
		return d
	}
	// An outcome is never evidence of acceptance or rejection. Failed sends can
	// have crossed the provider boundary; source completion may mean batching.
	switch f.State {
	case domain.TurnStateQueued:
		d.State, d.Evidence = "queued", "conversation_queue"
	case domain.TurnStateCancelled:
		d.State, d.Evidence = "cancelled", "conversation_queue"
	case domain.TurnStateRunning, domain.TurnStateCompleted, domain.TurnStateRecovered, domain.TurnStateInterrupted, domain.TurnStateFailed:
		d.State = "unconfirmed"
	}
	return d
}

func activityPresentation(a domain.ConversationActivity) *domain.MessagePresentation {
	var detail struct {
		Version       int                     `json:"version"`
		Origin        domain.MessageOrigin    `json:"origin"`
		Action        string                  `json:"action"`
		Event         string                  `json:"event"`
		State         string                  `json:"state"`
		Metadata      *domain.MessageMetadata `json:"messageMetadata"`
		AcceptedAt    json.RawMessage         `json:"acceptedAt"`
		RecordedAt    json.RawMessage         `json:"recordedAt"`
		OutputsSource string                  `json:"outputsSource"`
	}
	if json.Unmarshal(a.Detail, &detail) != nil || !knownMessageMetadata(detail.Metadata) {
		return nil
	}
	p := presentation(detail.Metadata, "incoming", "conversation_activity", a.ID, "detail.text")
	p.Content = &domain.MessagePresentationReference{Kind: "conversation_activity", ID: a.ID, Field: "detail.content"}
	switch {
	case a.Kind == domain.ActivityKindAOAction && detail.Action == "message.outgoing" && detail.Version == 1:
		p.Direction = "outgoing"
		if detail.OutputsSource != "" {
			p.Content = &domain.MessagePresentationReference{Kind: "report", ID: detail.OutputsSource, Field: "outputs"}
		}
		switch detail.State {
		case "sent":
			p.Delivery.SentAt = outgoingTimestamp(detail.AcceptedAt)
			if p.Delivery.SentAt != nil {
				p.Delivery.State, p.Delivery.Evidence = "sent", "outgoing_acceptance"
			} else {
				p.Delivery.State = "unconfirmed"
			}
		case "recorded":
			p.Delivery.State, p.Delivery.RecordedAt, p.Delivery.Evidence = "recorded", outgoingTimestamp(detail.RecordedAt), "passive_activity"
		case "failed", "cancelled", "unconfirmed":
			p.Delivery.State = detail.State
		case "pending":
			p.Delivery.State = "unconfirmed"
		}
	case a.Kind == domain.ActivityKindSystem && detail.Event == "agent.progress":
		p.Delivery.State, p.Delivery.RecordedAt, p.Delivery.Evidence = "recorded", timePointer(a.CreatedAt), "passive_activity"
	case a.Kind == domain.ActivityKindSystem && detail.Event == "steer" && a.Status == domain.ActivityStatusCompleted:
		protectHumanReportContent(p, detail.Origin)
		p.Delivery.State, p.Delivery.ProcessedAt, p.Delivery.Evidence = "processed", timePointer(a.CreatedAt), "accepted_steer_activity"
		p.Delivery.CarrierTurnID, p.Delivery.SteerActivityID = a.TurnID, a.ID
	default:
		return nil
	}
	return p
}

func timePointer(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	t = t.UTC()
	return &t
}
func nullTimePointer(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return timePointer(t.Time)
}

// Trigger JSON retains SQLite time strings; native receipts use RFC3339Nano.
// Invalid/missing data has no exact timestamp, never an activity-time fallback.
func outgoingTimestamp(raw json.RawMessage) *time.Time {
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	// modernc SQLite also accepts Go time.String values with a monotonic suffix.
	value, _, _ = strings.Cut(value, " m=")
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05.999999999+00:00", "2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05.999999999 -0700 MST"} {
		if t, err := time.Parse(layout, value); err == nil {
			return timePointer(t)
		}
	}
	return nil
}

// Sources may include coalesced reports. Their content remains inspectable, but
// the carrier receipt is not copied onto each retained report as a read receipt.
func (s *Store) projectReportSources(ctx context.Context, snapshot *ConversationSnapshot) error {
	var presentations []*domain.MessagePresentation
	for i := range snapshot.Messages {
		if p := snapshot.Messages[i].Presentation; p != nil {
			presentations = append(presentations, p)
		}
	}
	for i := range snapshot.Activities {
		if p := snapshot.Activities[i].Presentation; p != nil {
			presentations = append(presentations, p)
		}
	}
	ids := make([]string, 0)
	wanted := make(map[string]bool)
	for _, p := range presentations {
		for _, id := range presentationReportIDs(p.Metadata) {
			if wanted[id] {
				continue
			}
			if len(ids) == 64 {
				p.ReportsTruncated = true
				continue
			}
			wanted[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	raw, _ := json.Marshal(ids)
	rows, err := s.qr.SelectPresentationReports(ctx, string(raw))
	if err != nil {
		return err
	}
	reports := make(map[string]domain.MessagePresentationReport, len(rows))
	for _, r := range rows {
		text := r.Message
		if text == "" {
			text = r.Note
		}
		report := domain.MessagePresentationReport{ID: r.ID, Text: text, OutputsTruncated: r.OutputsTruncated.Bool}
		if raw, ok := r.Outputs.(string); ok {
			if err := json.Unmarshal([]byte(raw), &report.Outputs); err != nil {
				return err
			}
		}
		reports[r.ID] = report
	}
	attached := 0
	for _, p := range presentations {
		for _, id := range presentationReportIDs(p.Metadata) {
			if attached >= 64 {
				p.ReportsTruncated = true
				continue
			}
			if r, ok := reports[id]; ok {
				attached++
				p.Reports = append(p.Reports, r)
			} else {
				p.ReportsTruncated = true
			}
		}
	}
	return nil
}

func presentationReportIDs(m *domain.MessageMetadata) []string {
	var ids []string
	if m.ReportID != "" {
		ids = append(ids, m.ReportID)
	}
	for _, source := range m.Sources {
		if source.ReportID != "" {
			ids = append(ids, source.ReportID)
		}
	}
	return ids
}

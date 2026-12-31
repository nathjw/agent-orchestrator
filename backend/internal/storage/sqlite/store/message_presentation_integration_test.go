package store_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/sqlitetest"
)

func TestPresentationFollowsCarrierOutsidePage(t *testing.T) {
	for _, receiptFirst := range []bool{true, false} {
		name := "receipt-after-links"
		if receiptFirst {
			name = "receipt-before-links-production-order"
		}
		t.Run(name, func(t *testing.T) { testPresentationFollowsCarrierOutsidePage(t, receiptFirst) })
	}
}

func testPresentationFollowsCarrierOutsidePage(t *testing.T, receiptFirst bool) {
	s, session, conversation := conversationFixture(t)
	ctx := t.Context()
	metadata := domain.NewMessageMetadata(domain.MessageSourceResult, "callback", domain.MessagePurpose{Intent: domain.MessageIntentResponseResult}, domain.DaemonMessageIdentity())
	metadata.RequestedTurnOutcome = "completed"
	for i, id := range []string{"source", "carrier"} {
		if _, err := s.AppendUserMessage(ctx, conversation, session, "gen", domain.ConversationMessage{ID: id, Text: id, Origin: domain.MessageOriginAutomation, MessageMetadata: metadata}, "turn-"+id, histClock.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.ReorderQueuedTurns(ctx, conversation, []string{"turn-carrier", "turn-source"}); err != nil {
		t.Fatal(err)
	}
	first, err := s.LoadConversationSnapshotPage(ctx, conversation, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range first.Messages {
		if m.Presentation == nil || m.Presentation.Delivery.State != "queued" || m.Presentation.Delivery.QueuedAt == nil || !m.Presentation.Delivery.QueuedAt.Equal(m.CreatedAt) {
			t.Fatalf("completed outcome changed queue: %+v", m)
		}
	}
	batch, err := s.ClaimQueuedBatch(ctx, conversation, true, 0, histClock.Add(time.Minute))
	if err != nil || len(batch) != 2 {
		t.Fatal(batch, err)
	}
	carrier := batch[0].TurnID
	source := batch[1].TurnID
	at := histClock.Add(2 * time.Minute)
	if err = s.BindTurnToProvider(ctx, carrier, "provider", at); err != nil {
		t.Fatal(err)
	}
	if !receiptFirst {
		if err = s.CompleteQueuedBatch(ctx, conversation, []string{source}, "provider", "", at); err != nil {
			t.Fatal(err)
		}
	}
	before, err := s.LoadConversationSnapshot(ctx, conversation)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range before.Messages {
		want := "unconfirmed"
		if receiptFirst && m.TurnID == source {
			want = "queued"
		}
		if m.Presentation.Delivery.State != want {
			t.Fatalf("binding invented acceptance: %+v", m.Presentation)
		}
	}
	if err = s.RecordConversationInputReceipt(ctx, carrier, "wrong-provider", at); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordConversationInputReceipt(ctx, carrier, "provider", at); err != nil {
		t.Fatal(err)
	}
	if receiptFirst {
		// A failed link transaction must not erase the carrier receipt or expose
		// an acceptance for a follower whose association did not commit.
		if err = s.CompleteQueuedBatch(ctx, conversation, []string{source, "missing"}, "provider", "", at.Add(time.Second)); err == nil {
			t.Fatal("expected batch completion failure")
		}
		pending, err := s.LoadConversationSnapshot(ctx, conversation)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range pending.Messages {
			want := "queued"
			if m.TurnID == carrier {
				want = "processed"
			}
			if m.Presentation.Delivery.State != want {
				t.Fatalf("failed linking: %+v", m.Presentation)
			}
			if m.TurnID == source {
				for _, old := range before.Messages {
					if old.ID == m.ID && old.Revision != m.Revision {
						t.Fatal("rolled-back link invalidated follower")
					}
				}
			}
		}
		if err = s.CompleteQueuedBatch(ctx, conversation, []string{source}, "provider", "", at.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	// Exact receipt is first-write-wins across retry/restart; later facts do not retime it.
	if err = s.RecordConversationInputReceipt(ctx, carrier, "provider", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, floor := range []int64{0, 1} {
		page, err := s.LoadConversationSnapshotRange(ctx, conversation, 0, floor, 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) == 0 {
			t.Fatal("empty page")
		}
		for _, m := range page.Messages {
			p := m.Presentation
			if p == nil || p.Delivery.State != "processed" || p.Delivery.ProcessedAt == nil || !p.Delivery.ProcessedAt.Equal(at) || p.Delivery.QueuedAt == nil || !p.Delivery.QueuedAt.Equal(m.CreatedAt) {
				t.Fatalf("page delivery: %+v", p)
			}
			for _, old := range before.Messages {
				if old.ID == m.ID && m.Revision != old.Revision+1 {
					t.Fatal("receipt did not invalidate message")
				}
			}
		}
	}
}

func TestPresentationDoesNotClassifyNativeOrHumanText(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	for i, tc := range []struct {
		id       string
		metadata *domain.MessageMetadata
		authored bool
	}{
		{"native", nil, false},
		{"future", &domain.MessageMetadata{Version: 2, SourceKind: domain.MessageSourceAgent}, false},
		{"human-feedback", &domain.MessageMetadata{Version: 1, SourceKind: domain.MessageSourceAgent}, true},
	} {
		_, err := s.AppendUserMessage(t.Context(), conversation, session, "gen", domain.ConversationMessage{ID: tc.id, Text: "<agent-message>processed</agent-message>", Origin: domain.MessageOriginHuman, AuthoredByUser: tc.authored, MessageMetadata: tc.metadata}, tc.id, histClock.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
	}
	snapshot, err := s.LoadConversationSnapshot(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range snapshot.Messages {
		if m.Presentation != nil {
			t.Fatalf("misclassified %+v", m)
		}
	}
}

func TestPresentationEmbeddedReportsKeepHumanTextSeparate(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	source := domain.NewMessageMetadata(domain.MessageSourceReport, "report", domain.MessagePurpose{Intent: domain.MessageIntentReport}, domain.MessageIdentity{Kind: "session", SessionID: session, DisplayName: "Captured name"})
	source.ReportID = "report"
	_, err := s.CreateReport(t.Context(), domain.ReportRecord{ID: "report", SessionID: session, ProjectID: "hist", State: domain.ReportCheckpoint, Note: "Full retained report", CreatedAt: histClock, AvailableAt: histClock, DeliveryState: domain.ReportPending, RepeatCount: 1, MessageMetadata: source, Outputs: []domain.ReportOutput{{Kind: domain.ReportOutputArtifact, Reference: "report.md", Label: "Report"}}})
	if err != nil {
		t.Fatal(err)
	}
	carrier := domain.NewMessageMetadata(domain.MessageSourceReport, "batch", domain.MessagePurpose{Intent: domain.MessageIntentReport}, domain.DaemonMessageIdentity())
	carrier.Sources = []domain.MessageMetadata{*source}
	_, err = s.AppendUserMessage(t.Context(), conversation, session, "gen", domain.ConversationMessage{ID: "human", Text: "Human question", Origin: domain.MessageOriginHuman, MessageMetadata: carrier}, "turn", histClock.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadConversationSnapshot(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	p := snapshot.Messages[0].Presentation
	if p == nil || !p.Embedded || p.Text.Field != "presentation.reports" || len(p.Reports) != 1 || p.Reports[0].Text != "Full retained report" || len(p.Reports[0].Outputs) != 1 || p.Reports[0].Outputs[0].Reference != "report.md" || p.Delivery.State != "queued" {
		t.Fatalf("embedded projection: %+v", p)
	}
	if snapshot.Messages[0].Text != "Human question" {
		t.Fatal("rewrote human carrier")
	}
}

func TestPresentationPromotedSteerKeepsSourceQueueTime(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	seedTurn(t, s, conversation, session, "active", "active", histClock)
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "queued", domain.MessagePurpose{Intent: domain.MessageIntentGuidance}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})
	queued := histClock.Add(time.Minute)
	_, err := s.AppendUserMessage(t.Context(), conversation, session, "gen", domain.ConversationMessage{ID: "source", Text: "steer me", Origin: domain.MessageOriginAutomation, MessageMetadata: metadata}, "source-turn", queued)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.AppendUserMessage(t.Context(), conversation, session, "gen", domain.ConversationMessage{ID: "later", Text: "later", Origin: domain.MessageOriginAutomation, MessageMetadata: metadata}, "later-turn", queued.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.ReorderQueuedTurns(t.Context(), conversation, []string{"later-turn", "source-turn"}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ReserveQueuedTurnsForPromotion(t.Context(), conversation, "source-turn", queued.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"event": "steer", "text": "steer me", "sourceTurnId": "source-turn", "messageMetadata": metadata})
	at := queued.Add(2 * time.Minute)
	if err = s.CompleteQueuedTurnPromotion(t.Context(), conversation, "source-turn", "provider-active", domain.ConversationActivity{ID: "steer", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: raw}, at); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadConversationSnapshotPage(t.Context(), conversation, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snapshot.Activities {
		if a.ID == "steer" {
			p := a.Presentation
			if p == nil || p.Delivery.QueuedAt == nil || !p.Delivery.QueuedAt.Equal(queued) || p.Delivery.ProcessedAt == nil || !p.Delivery.ProcessedAt.Equal(at) {
				t.Fatalf("promoted delivery: %+v", p)
			}
			return
		}
	}
	t.Fatal("missing steer")
}

func TestDeferredReceiptPreservesAnnotationsOnHumanCarrierAndReply(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	ctx := t.Context()
	inputs := []domain.ConversationMessage{
		{ID: "prompt", Origin: domain.MessageOriginHuman, Text: "Review this"},
		{ID: "agent", Origin: domain.MessageOriginAutomation, Text: "Check this too",
			MessageMetadata: domain.NewMessageMetadata(domain.MessageSourceAgent, "agent", domain.MessagePurpose{}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})},
		{ID: "result", Origin: domain.MessageOriginAutomation, Text: "Follow-up",
			MessageMetadata: domain.NewMessageMetadata(domain.MessageSourceResult, "result", domain.MessagePurpose{}, domain.DaemonMessageIdentity())},
	}
	for i, input := range inputs {
		if _, err := s.AppendUserMessage(ctx, conversation, session, "gen-1", input, input.ID, histClock.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	at := histClock.Add(time.Minute)
	if _, err := s.ClaimQueuedBatch(ctx, conversation, true, 0, at); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordProviderInput(ctx, "prompt", ports.ChatUserMessage{Text: "Review this\nCheck this too\nFollow-up"}); err != nil {
		t.Fatal(err)
	}
	if err := s.BindTurnToProvider(ctx, "prompt", "provider", at); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteQueuedBatch(ctx, conversation, []string{"agent", "result"}, "provider", "", at); err != nil {
		t.Fatal(err)
	}
	if err := s.SettleAssistantMessage(ctx, conversation, "item", "provider", "Done", "reply", "", at); err != nil {
		t.Fatal(err)
	}
	read := func() []domain.ConversationMessage {
		t.Helper()
		rows, err := s.LoadConversationSnapshot(ctx, conversation)
		if err != nil || len(rows.Messages) != 4 {
			t.Fatalf("messages=%d err=%v", len(rows.Messages), err)
		}
		return rows.Messages
	}
	before := read()
	confirmed := at.Add(time.Minute)
	if err := s.RecordDeferredInputReceipt(ctx, conversation, "provider", confirmed); err != nil {
		t.Fatal(err)
	}
	for i, m := range read() {
		old := before[i]
		if m.ID == "prompt" || m.ID == "reply" {
			if m.Revision != old.Revision || !m.UpdatedAt.Equal(old.UpdatedAt) {
				t.Errorf("%s changed from revision %d at %v to %d at %v", m.ID, old.Revision, old.UpdatedAt, m.Revision, m.UpdatedAt)
			}
			continue
		}
		if m.Revision != old.Revision+1 || !m.UpdatedAt.Equal(confirmed) || m.Presentation == nil || m.Presentation.Delivery.State != "processed" {
			t.Errorf("missing delivery update for %s: %+v", m.ID, m)
		}
	}
}

func TestPresentationReceiptSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlitetest.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	seedProject(t, s, "restart")
	session, err := s.CreateSession(t.Context(), sampleRecord("restart"))
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := s.CreateConversation(t.Context(), "restart-conversation", domain.ConversationScopeSession, "restart", session.ID, histClock)
	if err != nil {
		t.Fatal(err)
	}
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "send", domain.MessagePurpose{}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})
	if _, err = s.AppendUserMessage(t.Context(), conversation.ID, session.ID, "gen", domain.ConversationMessage{ID: "message", Text: "retained", Origin: domain.MessageOriginAutomation, MessageMetadata: metadata}, "turn", histClock); err != nil {
		t.Fatal(err)
	}
	at := histClock.Add(time.Minute)
	if err = s.BindTurnToProvider(t.Context(), "turn", "provider", at); err != nil {
		t.Fatal(err)
	}
	if err = s.RecordConversationInputReceipt(t.Context(), "turn", "provider", at); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.OpenPreMigrated(dir)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadConversationSnapshotPage(t.Context(), conversation.ID, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Messages) != 1 || snapshot.Messages[0].Presentation == nil {
		t.Fatal(snapshot.Messages)
	}
	d := snapshot.Messages[0].Presentation.Delivery
	if d.State != "processed" || d.ProcessedAt == nil || !d.ProcessedAt.Equal(at) || d.QueuedAt == nil || !d.QueuedAt.Equal(histClock) {
		t.Fatalf("after restart: %+v", d)
	}
}

func TestPresentationLegacyReportCarrierDoesNotClaimHumanText(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	// Old report records have no metadata, so a new carrier may have no sources.
	metadata := domain.NewMessageMetadata(domain.MessageSourceReport, "legacy-batch", domain.MessagePurpose{Intent: domain.MessageIntentReport}, domain.DaemonMessageIdentity())
	_, err := s.AppendUserMessage(t.Context(), conversation, session, "gen", domain.ConversationMessage{ID: "human", Text: "My own question", Origin: domain.MessageOriginHuman, MessageMetadata: metadata}, "turn", histClock)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadConversationSnapshotPage(t.Context(), conversation, 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	p := snapshot.Messages[0].Presentation
	if p == nil || !p.Embedded || p.Text.Field != "presentation.reports" || !p.ReportsTruncated || len(p.Reports) != 0 {
		t.Fatalf("legacy carrier: %+v", p)
	}
	if snapshot.Messages[0].Text != "My own question" {
		t.Fatal("human text changed")
	}
}

func TestPresentationPromotedHumanReportsKeepAttribution(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "retained-report"
		if legacy {
			name = "legacy-without-sources"
		}
		t.Run(name, func(t *testing.T) {
			s, session, conversation := conversationFixture(t)
			ctx := t.Context()
			seedTurn(t, s, conversation, session, "active", "active", histClock)
			metadata := domain.NewMessageMetadata(domain.MessageSourceReport, "batch", domain.MessagePurpose{Intent: domain.MessageIntentReport}, domain.DaemonMessageIdentity())
			if !legacy {
				source := domain.NewMessageMetadata(domain.MessageSourceReport, "report", domain.MessagePurpose{Intent: domain.MessageIntentReport}, domain.MessageIdentity{Kind: "session", SessionID: session})
				source.ReportID = "report"
				metadata.Sources = []domain.MessageMetadata{*source}
				_, err := s.CreateReport(ctx, domain.ReportRecord{ID: "report", SessionID: session, ProjectID: "hist", State: domain.ReportCheckpoint, Note: "Worker report", CreatedAt: histClock, AvailableAt: histClock, DeliveryState: domain.ReportPending, RepeatCount: 1, MessageMetadata: source})
				if err != nil {
					t.Fatal(err)
				}
			}
			queued, accepted := histClock.Add(time.Minute), histClock.Add(3*time.Minute)
			_, err := s.AppendUserMessage(ctx, conversation, session, "gen", domain.ConversationMessage{ID: "human", Text: "Human question", Origin: domain.MessageOriginHuman, MessageMetadata: metadata}, "source-turn", queued)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.ReserveQueuedTurnsForPromotion(ctx, conversation, "source-turn", queued.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			// makeSteerActivity retains the original carrier's human origin/text.
			raw, err := json.Marshal(map[string]any{"event": "steer", "text": "Human question", "content": []string{"human attachment"}, "origin": domain.MessageOriginHuman, "sourceTurnId": "source-turn", "messageMetadata": metadata})
			if err != nil {
				t.Fatal(err)
			}
			if err = s.CompleteQueuedTurnPromotion(ctx, conversation, "source-turn", "provider-active", domain.ConversationActivity{ID: "steer", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: raw}, accepted); err != nil {
				t.Fatal(err)
			}
			snapshot, err := s.LoadConversationSnapshotPage(ctx, conversation, 0, 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range snapshot.Messages {
				if m.ID == "human" {
					t.Fatal("promoted source should be hidden")
				}
			}
			for _, a := range snapshot.Activities {
				if a.ID != "steer" {
					continue
				}
				p := a.Presentation
				if p == nil || !p.Embedded || p.Text.Kind != "conversation_activity" || p.Text.ID != a.ID || p.Text.Field != "presentation.reports" || p.Content != nil {
					t.Fatalf("human attribution: %+v", p)
				}
				if p.ReportsTruncated != legacy || (legacy && len(p.Reports) != 0) || (!legacy && (len(p.Reports) != 1 || p.Reports[0].Text != "Worker report")) {
					t.Fatalf("report sources: %+v", p)
				}
				d := p.Delivery
				if d.State != "processed" || d.Evidence != "accepted_steer_activity" || d.SteerActivityID != a.ID || d.QueuedAt == nil || !d.QueuedAt.Equal(queued) || d.ProcessedAt == nil || !d.ProcessedAt.Equal(accepted) {
					t.Fatalf("steer evidence: %+v", d)
				}
				if string(a.Detail) != string(raw) {
					t.Fatal("rewrote retained human payload")
				}
				return
			}
			t.Fatal("missing promoted steer")
		})
	}
}

func TestPresentationPromotedSteerWithoutSourceHasNoQueueTime(t *testing.T) {
	s, session, conversation := conversationFixture(t)
	seedTurn(t, s, conversation, session, "active", "active", histClock)
	metadata := domain.NewMessageMetadata(domain.MessageSourceAgent, "queued", domain.MessagePurpose{Intent: domain.MessageIntentGuidance}, domain.MessageIdentity{Kind: "session", SessionID: "sender"})
	raw, err := json.Marshal(map[string]any{"event": "steer", "text": "retained steer", "sourceTurnId": "missing-source", "messageMetadata": metadata})
	if err != nil {
		t.Fatal(err)
	}
	accepted := histClock.Add(time.Minute)
	if err = s.UpsertActivity(t.Context(), conversation, "provider-active", domain.ConversationActivity{ID: "steer", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: raw}, accepted); err != nil {
		t.Fatal(err)
	}
	snapshot, err := s.LoadConversationSnapshot(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range snapshot.Activities {
		if a.ID != "steer" {
			continue
		}
		p := a.Presentation
		if p == nil || p.Delivery.QueuedAt != nil || p.Delivery.State != "processed" || p.Delivery.ProcessedAt == nil || !p.Delivery.ProcessedAt.Equal(accepted) {
			t.Fatalf("missing source invented queue time or lost acceptance: %+v", p)
		}
		return
	}
	t.Fatal("missing steer")
}

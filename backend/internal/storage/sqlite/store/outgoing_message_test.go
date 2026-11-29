package store_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

func outgoingMetadata(sender, recipient domain.SessionID, id string) *domain.MessageMetadata {
	m := domain.NewMessageMetadata(domain.MessageSourceAgent, id, domain.MessagePurpose{Intent: domain.MessageIntentGuidance, Summary: "Review this"}, domain.MessageIdentity{Kind: "session", SessionID: sender, DisplayName: "Sender at send time"})
	m.Sender = &m.Emitter
	m.Recipient = &domain.MessageIdentity{Kind: "session", SessionID: recipient, DisplayName: "Recipient at send time"}
	return m
}
func outgoingRows(t *testing.T, s *sqlite.Store, conversation string) []domain.ConversationActivity {
	t.Helper()
	snapshot, err := s.LoadConversationSnapshot(t.Context(), conversation)
	if err != nil {
		t.Fatal(err)
	}
	var result []domain.ConversationActivity
	for _, a := range snapshot.Activities {
		var d struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(a.Detail, &d)
		if d.Action == "message.outgoing" {
			result = append(result, a)
		}
	}
	return result
}
func outgoingDetail(t *testing.T, a domain.ConversationActivity) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(a.Detail, &d); err != nil {
		t.Fatal(err)
	}
	return d
}
func outgoingPeer(t *testing.T, s *sqlite.Store, name string) (domain.SessionID, string) {
	t.Helper()
	r := sampleRecord("hist")
	r.DisplayName = name
	r.Mode = domain.SessionModeChat
	rec, err := s.CreateSession(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateConversation(t.Context(), "conversation-"+name, domain.ConversationScopeSession, "hist", rec.ID, histClock)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimChatControllerGeneration(t.Context(), rec.ID, "gen-peer"); err != nil {
		t.Fatal(err)
	}
	return rec.ID, c.ID
}
func TestOutgoingDirectMessagesAreAtomicDistinctAndNotCommandInferences(t *testing.T) {
	s, sender, senderConversation := conversationFixture(t)
	for _, name := range []string{"one", "two"} {
		target, conversation := outgoingPeer(t, s, name)
		m := domain.ConversationMessage{ID: "message-" + name, ClientMessageID: "same-client-id", Text: "ao send --help; quoted command is content", Origin: domain.MessageOriginAutomation, SenderSessionID: string(sender), MessageMetadata: outgoingMetadata(sender, target, "same-client-id")}
		for attempt := 0; attempt < 2; attempt++ {
			created, err := s.AppendUserMessage(t.Context(), conversation, target, "gen-peer", m, "turn-"+name, histClock)
			if err != nil || created != (attempt == 0) {
				t.Fatalf("append=%v %v", created, err)
			}
		}
		rows, err := s.ConversationMessages(t.Context(), conversation)
		if err != nil || len(rows) != 1 {
			t.Fatalf("recipient messages=%+v %v", rows, err)
		}
	}
	rows := outgoingRows(t, s, senderConversation)
	if len(rows) != 2 || rows[0].ID == rows[1].ID {
		t.Fatalf("outgoing=%+v", rows)
	}
	for _, a := range rows {
		d := outgoingDetail(t, a)
		if d["state"] != "sent" || d["acceptedAt"] == nil || d["text"] != "ao send --help; quoted command is content" {
			t.Fatalf("detail=%v", d)
		}
	}
	// Neither shell commands nor human/native messages manufacture communications.
	if err := s.UpsertActivity(t.Context(), senderConversation, "", domain.ConversationActivity{ID: "help", Kind: domain.ActivityKindCommand, Status: domain.ActivityStatusCompleted, Summary: "ao send --help"}, histClock); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendUserMessage(t.Context(), senderConversation, sender, "gen-1", domain.ConversationMessage{ID: "human", Text: "ao send --session target", Origin: domain.MessageOriginHuman}, "human-turn", histClock); err != nil {
		t.Fatal(err)
	}
	if len(outgoingRows(t, s, senderConversation)) != 2 {
		t.Fatal("phantom command/human send")
	}
}
func TestOutgoingTrackedAcceptanceAndFailureDoNotMeanTurnCompletion(t *testing.T) {
	s, sender, conversation := conversationFixture(t)
	target, _ := outgoingPeer(t, s, "target")
	for _, outcome := range []string{"accepted", "failed", "delivery_unknown"} {
		w := coordinatedRequest(outcome, sender, target)
		w.CreatedAt = histClock
		w.PayloadJSON = `{"message":"Full original text","notificationPolicy":"on-completion"}`
		w.MessageMetadata = outgoingMetadata(sender, target, domain.CoordinationWorkDeliveryID(w.ID))
		w.MessageMetadata.RequestID = w.ID
		if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
			t.Fatal(err)
		}
		rows := outgoingRows(t, s, conversation)
		d := outgoingDetail(t, rows[len(rows)-1])
		if d["state"] != "pending" || d["acceptedAt"] != nil {
			t.Fatalf("premature sent: %v", d)
		}
		if outcome == "accepted" {
			if err := s.AcceptCoordinationChatTurn(t.Context(), w.ID, "turn", histClock.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if err := s.FinishCoordinationWork(t.Context(), w.ID, "failed", "", "later turn failure", histClock.Add(2*time.Minute)); err != nil {
				t.Fatal(err)
			}
		} else if err := s.FinishCoordinationWork(t.Context(), w.ID, outcome, "", "delivery rejected or uncertain", histClock.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		if _, fresh, err := s.ReserveCoordinationWork(t.Context(), w); err != nil || fresh {
			t.Fatalf("retry=%v %v", fresh, err)
		}
	}
	rows := outgoingRows(t, s, conversation)
	if len(rows) != 3 {
		t.Fatalf("rows=%d", len(rows))
	}
	for i, want := range []string{"sent", "failed", "unconfirmed"} {
		d := outgoingDetail(t, rows[i])
		if d["state"] != want || (d["acceptedAt"] != nil) != (want == "sent") {
			t.Fatalf("detail=%v want=%s", d, want)
		}
	}
}
func TestOutgoingSteerReservationAcceptanceAndRejection(t *testing.T) {
	s, sender, conversation := conversationFixture(t)
	target, targetConversation := outgoingPeer(t, s, "target")
	for _, state := range []string{"reserved", "accepted", "rejected"} {
		raw, _ := json.Marshal(map[string]any{"text": "Steering text", "messageMetadata": outgoingMetadata(sender, target, state)})
		if _, _, err := s.ReserveSteerDelivery(t.Context(), targetConversation, state, string(raw), histClock); err != nil {
			t.Fatal(err)
		}
		switch state {
		case "accepted":
			if err := s.CompleteSteerDelivery(t.Context(), targetConversation, state, "", domain.ConversationActivity{ID: "accepted-steer", ProviderItemID: "accepted-steer", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Summary: "steer"}, histClock.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		case "rejected":
			if err := s.RejectSteerDelivery(t.Context(), targetConversation, state, domain.ConversationSteerRejectionKind("provider_rejected"), "Rejected", histClock.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		if _, created, err := s.ReserveSteerDelivery(t.Context(), targetConversation, state, string(raw), histClock.Add(time.Hour)); err != nil || created {
			t.Fatalf("retry=%v %v", created, err)
		}
	}
	rows := outgoingRows(t, s, conversation)
	if len(rows) != 3 {
		t.Fatalf("rows=%+v", rows)
	}
	for i, want := range []string{"unconfirmed", "sent", "failed"} {
		d := outgoingDetail(t, rows[i])
		if d["state"] != want {
			t.Fatalf("detail=%v", d)
		}
	}
}
func TestOutgoingProgressAndReportHaveIndependentFacts(t *testing.T) {
	s, sender, conversation := conversationFixture(t)
	target, targetConversation := outgoingPeer(t, s, "target")
	m := outgoingMetadata(sender, target, "progress")
	m.SourceKind = domain.MessageSourceProgress
	m.Intent = domain.MessageIntentProgress
	raw, _ := json.Marshal(map[string]any{"messageMetadata": m, "event": "agent.progress", "text": "  original whitespace  "})
	a := domain.ConversationActivity{ID: "progress", ProviderItemID: "progress", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: raw}
	for i := 0; i < 2; i++ {
		if err := s.UpsertActivity(t.Context(), targetConversation, "", a, histClock.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	m = outgoingMetadata(sender, target, "report")
	m.SourceKind = domain.MessageSourceReport
	m.Intent = domain.MessageIntentReport
	r := domain.ReportRecord{ID: "report", DeliveryState: domain.ReportPending, SessionID: sender, ProjectID: "hist", State: domain.ReportCheckpoint, Note: "Saved progress", CreatedAt: histClock, AvailableAt: histClock, RepeatCount: 1, MessageMetadata: m, Outputs: []domain.ReportOutput{{Kind: domain.ReportOutputArtifact, Reference: "report.md"}}}
	if _, err := s.CreateReport(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	rows := outgoingRows(t, s, conversation)
	if len(rows) != 2 {
		t.Fatalf("rows=%+v", rows)
	}
	if d := outgoingDetail(t, rows[0]); d["state"] != "recorded" || d["acceptedAt"] != nil || d["recordedAt"] == nil || d["text"] != "  original whitespace  " {
		t.Fatalf("progress=%v", d)
	}
	if d := outgoingDetail(t, rows[1]); d["state"] != "pending" {
		t.Fatalf("report=%v", d)
	}
	if _, err := s.ClaimPendingReportBatch(t.Context(), "hist", "token", histClock); err != nil {
		t.Fatal(err)
	}
	if err := s.BindReportBatchRecipient(t.Context(), "hist", "token", domain.MessageIdentity{Kind: "session", SessionID: target, DisplayName: "Accepted target"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcknowledgeReportBatch(t.Context(), "hist", "token", histClock.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows = outgoingRows(t, s, conversation)
	d := outgoingDetail(t, rows[1])
	if len(rows) != 2 || d["state"] != "sent" || d["reportId"] != "report" {
		t.Fatalf("report=%v", d)
	}
}

func TestOutgoingNativeAcceptanceIsExactAndDurable(t *testing.T) {
	dir := t.TempDir()
	s, err := sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	seedProject(t, s, "hist")
	senderRecord, err := s.CreateSession(t.Context(), sampleRecord("hist"))
	if err != nil {
		t.Fatal(err)
	}
	sender := senderRecord.ID
	senderConversation, err := s.CreateConversation(t.Context(), "sender", domain.ConversationScopeSession, "hist", sender, histClock)
	if err != nil {
		t.Fatal(err)
	}
	conversation := senderConversation.ID
	r := sampleRecord("hist")
	r.Mode = domain.SessionModeTUI
	r.Metadata.RuntimeLaunchID = "launch-1"
	target, err := s.CreateSession(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	metadata := outgoingMetadata(sender, target.ID, "session-send:one")
	reserve := func(text string) (string, error) {
		return s.ReserveNativeOutgoing(t.Context(), target.ID, "session-send:one", "launch-1", text, metadata, histClock)
	}
	if state, err := reserve("original"); err != nil || state != "" {
		t.Fatalf("reserve=%s %v", state, err)
	}
	if state, err := reserve("original"); err != nil || state != "unconfirmed" {
		t.Fatalf("retry=%s %v", state, err)
	}
	if _, err := reserve("conflicting content"); err == nil {
		t.Fatal("conflicting retry accepted")
	}
	project := func(key string) {
		t.Helper()
		rec, _, err := s.GetSession(t.Context(), target.ID)
		if err != nil {
			t.Fatal(err)
		}
		rec.UpdatedAt = histClock.Add(time.Minute)
		applied, err := s.UpdateSessionFromActivitySignalAndAcceptSemanticDelivery(t.Context(), rec, rec.Revision, key)
		if err != nil || !applied {
			t.Fatalf("receipt=%v %v", applied, err)
		}
	}
	project("unrelated")
	if d := outgoingDetail(t, outgoingRows(t, s, conversation)[0]); d["state"] != "unconfirmed" {
		t.Fatalf("unrelated acceptance: %v", d)
	}
	project("session-send:one")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = sqlite.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	if state, err := reserve("original"); err != nil || state != "sent" {
		t.Fatalf("accepted replay=%s %v", state, err)
	}
	if err := s.FailNativeOutgoing(t.Context(), target.ID, "session-send:one", "unconfirmed", "late timeout", histClock.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	d := outgoingDetail(t, outgoingRows(t, s, conversation)[0])
	if d["state"] != "sent" || d["acceptedAt"] == nil {
		t.Fatalf("late error overwrote receipt: %v", d)
	}
}

func TestOutgoingDaemonWorkDoesNotImpersonateSession(t *testing.T) {
	s, sender, conversation := conversationFixture(t)
	target, _ := outgoingPeer(t, s, "target")
	w := coordinatedRequest("daemon-followup", sender, target)
	w.MessageMetadata = domain.NewMessageMetadata(domain.MessageSourceQueue, domain.CoordinationWorkDeliveryID(w.ID), domain.MessagePurpose{Intent: domain.MessageIntentWorkflowFollowup}, domain.DaemonMessageIdentity())
	w.WakeState = "unavailable"
	if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	rows := outgoingRows(t, s, conversation)
	if len(rows) != 1 {
		t.Fatalf("rows=%+v", rows)
	}
	d := outgoingDetail(t, rows[0])
	m := d["messageMetadata"].(map[string]any)
	if m["sender"] != nil || m["emitter"].(map[string]any)["kind"] != "daemon" || d["notificationPolicy"] != "none" {
		t.Fatalf("daemon attribution=%v", d)
	}
	// Startup bookkeeping uses target as caller; it is not a real self-send.
	w = coordinatedRequest("daemon-startup", sender, sender)
	w.MessageMetadata = domain.NewMessageMetadata(domain.MessageSourceQueue, "startup", domain.MessagePurpose{}, domain.DaemonMessageIdentity())
	if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	if len(outgoingRows(t, s, conversation)) != 1 {
		t.Fatal("daemon self-caller became outgoing")
	}
}

func TestOutgoingUpdatesStayInTheCapturedSenderConversation(t *testing.T) {
	s, sender, conversation := conversationFixture(t)
	target, _ := outgoingPeer(t, s, "target")
	w := coordinatedRequest("captured-owner", sender, target)
	w.MessageMetadata = outgoingMetadata(sender, target, "work:captured-owner")
	if _, _, err := s.ReserveCoordinationWork(t.Context(), w); err != nil {
		t.Fatal(err)
	}
	before := outgoingRows(t, s, conversation)[0]
	newer, err := s.CreateConversation(t.Context(), "new-project-conversation", domain.ConversationScopeProject, "hist", sender, histClock.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptCoordinationChatTurn(t.Context(), w.ID, "turn", histClock.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	after := outgoingRows(t, s, conversation)
	if len(after) != 1 || after[0].ID != before.ID || after[0].Sequence != before.Sequence || !after[0].CreatedAt.Equal(before.CreatedAt) {
		t.Fatalf("moved outgoing=%+v", after)
	}
	if len(outgoingRows(t, s, newer.ID)) != 0 {
		t.Fatal("outgoing moved to newer conversation")
	}
}

func TestOutgoingMissingRecipientDoesNotAbortSourceDelivery(t *testing.T) {
	for _, source := range []string{"message", "steer", "transition"} {
		for _, recipient := range []string{"absent", "empty"} {
			t.Run(source+"/"+recipient, func(t *testing.T) {
				s, sender, senderConversation := conversationFixture(t)
				ctx := t.Context()
				target, targetConversation := outgoingPeer(t, s, "target")
				metadata := outgoingMetadata(sender, target, "delivery")
				if recipient == "absent" {
					metadata.Recipient = nil
				} else {
					metadata.Recipient.SessionID = ""
				}
				before, err := s.ConversationForSession(ctx, sender)
				if err != nil {
					t.Fatal(err)
				}
				switch source {
				case "message":
					message := domain.ConversationMessage{ID: "message", ClientMessageID: "delivery", Text: "original content", Origin: domain.MessageOriginAutomation, SenderSessionID: string(sender), MessageMetadata: metadata}
					for attempt := 0; attempt < 2; attempt++ {
						if created, err := s.AppendUserMessage(ctx, targetConversation, target, "gen-peer", message, "turn", histClock); err != nil || created != (attempt == 0) {
							t.Fatalf("append: created=%v err=%v", created, err)
						}
					}
					messages, err := s.ConversationMessages(ctx, targetConversation)
					if err != nil || len(messages) != 1 || messages[0].Text != message.Text || !reflect.DeepEqual(messages[0].MessageMetadata, metadata) {
						t.Fatalf("source message lost: %+v err=%v", messages, err)
					}
				case "steer":
					raw, err := json.Marshal(map[string]any{"text": "original content", "messageMetadata": metadata})
					if err != nil {
						t.Fatal(err)
					}
					for attempt := 0; attempt < 2; attempt++ {
						if _, created, err := s.ReserveSteerDelivery(ctx, targetConversation, "delivery", string(raw), histClock); err != nil || created != (attempt == 0) {
							t.Fatalf("reserve: created=%v err=%v", created, err)
						}
					}
					if err := s.CompleteSteerDelivery(ctx, targetConversation, "delivery", "", domain.ConversationActivity{ID: "accepted", ProviderItemID: "accepted", Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Summary: "steer"}, histClock.Add(time.Minute)); err != nil {
						t.Fatal(err)
					}
					receipt, found, err := s.SteerDelivery(ctx, targetConversation, "delivery")
					if err != nil || !found || receipt.State != domain.ConversationSteerAccepted || receipt.RequestJSON != string(raw) || receipt.SettledAt == nil {
						t.Fatalf("source steer lost: %+v found=%v err=%v", receipt, found, err)
					}
				case "transition":
					tr, created, err := s.CreateSessionInterfaceTransition(ctx, domain.SessionInterfaceTransition{ID: "transition", SessionID: target, SourceMode: domain.SessionModeChat, TargetMode: domain.SessionModeTUI, Policy: domain.SessionInterfaceTransitionDrain, HistoryPolicy: domain.SessionInterfaceTransitionHistoryStrict, Phase: domain.SessionInterfaceTransitionRequested, CreatedAt: histClock, UpdatedAt: histClock})
					if err != nil || !created {
						t.Fatalf("transition: created=%v err=%v", created, err)
					}
					if err := s.EnqueueSessionInterfaceTransitionMessage(ctx, tr.ID, "delivery", "original content", histClock, ports.MessageDeliveryOptions{SenderSessionID: string(sender), MessageMetadata: metadata}); err != nil {
						t.Fatal(err)
					}
					pending, err := s.ListPendingSessionInterfaceTransitionMessages(ctx, tr.ID)
					if err != nil || len(pending) != 1 || pending[0].Message != "original content" || !reflect.DeepEqual(pending[0].MessageMetadata, metadata) {
						t.Fatalf("source outbox lost: %+v err=%v", pending, err)
					}
					if err := s.MarkSessionInterfaceTransitionMessageDelivered(ctx, pending[0].ID, histClock.Add(time.Minute)); err != nil {
						t.Fatal(err)
					}
					pending, err = s.ListPendingSessionInterfaceTransitionMessages(ctx, tr.ID)
					if err != nil || len(pending) != 0 {
						t.Fatalf("outbox acknowledgement failed: %+v err=%v", pending, err)
					}
				}
				after, err := s.ConversationForSession(ctx, sender)
				if err != nil {
					t.Fatal(err)
				}
				if rows := outgoingRows(t, s, senderConversation); len(rows) != 0 || after.LatestSequence != before.LatestSequence {
					t.Fatalf("invalid outgoing projection changed sender: activities=%+v sequence=%d -> %d", rows, before.LatestSequence, after.LatestSequence)
				}
			})
		}
	}
}

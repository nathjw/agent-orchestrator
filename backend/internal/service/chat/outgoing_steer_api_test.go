package chat_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
)

func TestAgentSteerAPIWithoutClientIDRecordsOutgoingAcceptance(t *testing.T) {
	h, provider := steerHarness(t)
	ctx := t.Context()
	now := h.now()
	sender, err := h.st.CreateSession(ctx, domain.SessionRecord{ProjectID: testProject, Kind: domain.KindWorker, Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, DisplayName: "Sender", CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := h.st.CreateConversation(ctx, "sender", domain.ConversationScopeSession, testProject, sender.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	controller := controllers.ConversationsController{Svc: h.svc}
	router.Route("/api/v1", controller.Register)
	// Two intentional unkeyed calls remain distinct; a keyed retry stays one send.
	for _, key := range []string{"", "", "keyed", "keyed"} {
		body := map[string]any{"text": "Original guidance", "senderSessionId": sender.ID, "notificationPolicy": "none", "purpose": map[string]string{"intent": "guidance", "summary": "Keep scope"}}
		if key != "" {
			body["clientMessageId"] = key
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/"+string(testSession)+"/conversation/steer", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != http.StatusAccepted {
			t.Fatalf("steer response=%d %s", response.Code, response.Body.String())
		}
	}
	calls := provider.steers()
	if len(calls) != 3 {
		t.Fatalf("provider steers=%d", len(calls))
	}
	snapshot, err := h.st.LoadConversationSnapshot(ctx, conversation.ID)
	if err != nil || len(snapshot.Activities) != 3 {
		t.Fatalf("sender activities=%+v err=%v", snapshot.Activities, err)
	}
	ids := map[string]bool{}
	for i, a := range snapshot.Activities {
		var d domain.OutgoingMessageDetail
		if err := json.Unmarshal(a.Detail, &d); err != nil {
			t.Fatal(err)
		}
		key := calls[i].msg.ClientMessageID
		if key == "" || ids[key] {
			t.Fatalf("missing/duplicate attempt identity: %q", key)
		}
		ids[key] = true
		if a.ID != domain.OutgoingDeliveryActivityID(testSession, key) || d.State != "sent" || string(d.AcceptedAt) == "null" || len(d.AcceptedAt) == 0 || d.Text != "Original guidance" {
			t.Fatalf("outgoing=%+v activity=%+v", d, a)
		}
		if d.MessageMetadata.Sender.SessionID != sender.ID || d.MessageMetadata.Recipient.SessionID != testSession || d.MessageMetadata.Intent != domain.MessageIntentGuidance || d.MessageMetadata.Summary != "Keep scope" {
			t.Fatalf("metadata=%+v", d.MessageMetadata)
		}
		receipt, found, err := h.st.SteerDelivery(ctx, h.ctrl.ConversationID(), key)
		if err != nil || !found || receipt.State != "accepted" {
			t.Fatalf("receipt=%+v found=%v err=%v", receipt, found, err)
		}
	}
	recipient := h.awaitSnapshot(t, func(s store.ConversationSnapshot) bool { return len(steerMarkers(s)) == 3 })
	if len(recipient.Turns) != 1 {
		t.Fatalf("steer opened extra turns: %+v", recipient.Turns)
	}
}

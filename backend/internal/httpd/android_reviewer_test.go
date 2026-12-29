package httpd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
)

// Keep the worker and the reviewer completely independent behind the real
// secondary router. Refuse the unguarded approval and input routes.
type androidReviewer struct {
	*androidChat
	reviewer androidChat
}

func (a *androidReviewer) SnapshotPageForReview(ctx context.Context, id string, before, limit int64) (chat.Snapshot, error) {
	if id != "panel-b" || before != 0 || limit != 12 {
		return chat.Snapshot{}, ports.ErrSessionNotFound
	}
	s, err := a.reviewer.Snapshot(ctx, "lab-1")
	s.Conversation.ID = "panel-thread"
	s.Harness = domain.HarnessCodex
	return s, err
}

func (a *androidReviewer) SendForOwner(ctx context.Context, owner domain.ConversationOwner, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	if owner != domain.ReviewConversationOwner("panel-b") {
		return domain.ConversationTurn{}, ports.ErrSessionNotFound
	}
	return a.reviewer.Send(ctx, "lab-1", msg)
}

func (a *androidReviewer) ResolveReviewedForReview(_ context.Context, id, request string, expected chat.InteractionReference, decision string, input *ports.ChatInputResponse) error {
	if id != "panel-b" || expected != (chat.InteractionReference{ConversationID: "panel-thread", ActivityID: "first", Revision: 2}) {
		return ports.ErrChatRequestNotPending
	}
	if request == "0" && decision == "deny" && input == nil ||
		request == "q:1" && decision == "" && input != nil && input.Action == "accept" && input.Content["trail"] == "north" {
		return nil
	}
	return ports.ErrChatDecisionNotOffered
}

func (*androidReviewer) ResolveForOwner(context.Context, domain.ConversationOwner, string, ports.ChatDecision) error {
	return ports.ErrChatUnsupported
}
func (*androidReviewer) ResolveInputForOwner(context.Context, domain.ConversationOwner, string, ports.ChatInputResponse) error {
	return ports.ErrChatUnsupported
}
func (*androidReviewer) CompactForOwner(context.Context, domain.ConversationOwner) (ports.ChatCompactionResult, error) {
	return ports.ChatCompactionResult{}, ports.ErrChatUnsupported
}
func (*androidReviewer) InterruptForOwner(context.Context, domain.ConversationOwner) error {
	return ports.ErrChatUnsupported
}
func (*androidReviewer) ModelsForOwner(context.Context, domain.ConversationOwner) ([]ports.ChatModel, domain.ConversationSettings, error) {
	return nil, domain.ConversationSettings{}, ports.ErrChatUnsupported
}
func (*androidReviewer) SetTurnSettingsForOwner(context.Context, domain.ConversationOwner, domain.ConversationSettings) (domain.ConversationSettings, error) {
	return domain.ConversationSettings{}, chat.ErrReviewerPermissionsFixed
}

func TestAndroidReviewerOwner(t *testing.T) {
	service := &androidReviewer{androidChat: &androidChat{}}
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Conversations: service}, ControlDeps{})
	const base = "/api/v1/reviews/panel-b/conversation"
	const ref = `"expected":{"conversationId":"panel-thread","activityId":"first","revision":2}`
	for _, test := range []struct {
		path, payload string
		status        int
	}{
		{"/messages", `{"text":"which trail","clientMessageId":"once"}`, 202},
		{"/messages", `{"text":"which trail","clientMessageId":"once"}`, 202},
		{"/approvals/0/resolve", `{"decisionId":"deny",` + ref + `}`, 204},
		{"/inputs/q%3A1/resolve", `{"action":"accept","content":{"trail":"north"},` + ref + `}`, 204},
		{"/approvals/0/resolve", `{"decisionId":"deny",` + strings.Replace(ref, "panel-thread", "thread", 1) + `}`, 409},
		{"?limit=12", "", 200},
	} {
		method := http.MethodPost
		if test.payload == "" {
			method = http.MethodGet
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, base+test.path, strings.NewReader(test.payload)))
		if rec.Code != test.status {
			t.Fatalf("%s: %d %s", test.path, rec.Code, rec.Body)
		}
		if method == http.MethodGet && (!strings.Contains(rec.Body.String(), `"reviewId":"panel-b"`) || !strings.Contains(rec.Body.String(), "which trail")) {
			t.Fatalf("review history: %s", rec.Body)
		}
	}
	if len(service.messages) != 0 || len(service.reviewer.messages) != 1 {
		t.Fatal("wrong recipient or duplicate")
	}
}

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
	reviewsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/review"
)

type androidPasses struct {
	reviewsvc.Manager
	active string
}

func (p *androidPasses) AcquireReviewPass(_ context.Context, reviewID, runID string) (func(), error) {
	if reviewID != "panel-b" || p.active != runID {
		return nil, reviewsvc.ErrConflict
	}
	return func() {}, nil
}

// Keep the worker and the reviewer completely independent behind the real
// secondary router. Refuse the unguarded approval and input routes.
type androidReviewer struct {
	*androidChat
	reviewer  androidChat
	mutations int
}

func (a *androidReviewer) SnapshotPageForReview(ctx context.Context, id string, before, limit int64) (chat.Snapshot, error) {
	if id == "large" && (before == 0 && limit == 12 || before == 2 && limit == 1) {
		return chat.Snapshot{SessionID: "lab-1", Mode: domain.SessionModeChat, Controller: ports.ChatControllerReady,
			Conversation: domain.ConversationRecord{ID: "large-thread", ActiveBranchID: "main", LatestSequence: 1, Settings: domain.ConversationSettings{Model: strings.Repeat("x", 256<<10)}},
			Messages:     []domain.ConversationMessage{{ID: "report", Sequence: 1, Revision: 7, Role: "assistant", Text: strings.Repeat("🌊", 900000)}}}, nil
	}
	if id != "panel-b" || before != 0 || limit != 12 {
		return chat.Snapshot{}, ports.ErrSessionNotFound
	}
	s, err := a.reviewer.Snapshot(ctx, "lab-1")
	s.Conversation.ID = "panel-thread"
	s.Conversation.ActiveBranchID = "panel-thread:root"
	s.Harness = domain.HarnessCodex
	return s, err
}

func (a *androidReviewer) SendForReview(ctx context.Context, target chat.ReviewTarget, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	if target.ReviewID != "panel-b" {
		return domain.ConversationTurn{}, ports.ErrSessionNotFound
	}
	if target.ConversationID != "" && (target.ConversationID != "panel-thread" || target.ActiveBranchID != "panel-thread:root") {
		return domain.ConversationTurn{}, chat.ErrReviewChanged
	}
	a.mutations++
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
func (a *androidReviewer) InterruptForReview(_ context.Context, target chat.ReviewTarget) error {
	if target.TurnID != "turn" || target.ProviderTurnID != "provider" ||
		target.ConversationID != "panel-thread" || target.ActiveBranchID != "panel-thread:root" {
		return chat.ErrReviewChanged
	}
	a.mutations++
	return nil
}
func (*androidReviewer) ModelsForOwner(context.Context, domain.ConversationOwner) ([]ports.ChatModel, domain.ConversationSettings, error) {
	return nil, domain.ConversationSettings{}, ports.ErrChatUnsupported
}
func (a *androidReviewer) SetTurnSettingsForReview(_ context.Context, target chat.ReviewTarget, settings domain.ConversationSettings) (domain.ConversationSettings, error) {
	if target.ConversationID != "panel-thread" || target.ActiveBranchID != "panel-thread:root" {
		return domain.ConversationSettings{}, chat.ErrReviewChanged
	}
	if settings.ApprovalMode != "" {
		return domain.ConversationSettings{}, chat.ErrReviewerPermissionsFixed
	}
	a.mutations++
	return settings, nil
}

func TestAndroidReviewerOwner(t *testing.T) {
	service := &androidReviewer{androidChat: &androidChat{}}
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Conversations: service, Reviews: &androidPasses{active: "run-b"}}, ControlDeps{})
	const base = "/api/v1/reviews/panel-b/conversation"
	const ref = `"expected":{"conversationId":"panel-thread","activityId":"first","revision":2}`
	for _, test := range []struct {
		path, payload string
		status        int
	}{
		{"/messages?expectedRunId=run-b&expectedConversationId=panel-thread&expectedActiveBranchId=panel-thread%3Aroot", `{"text":"which trail","clientMessageId":"once"}`, 202},
		{"/messages?expectedRunId=run-b&expectedConversationId=panel-thread&expectedActiveBranchId=panel-thread%3Aroot", `{"text":"which trail","clientMessageId":"once"}`, 202},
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

// Replace the pass after the HTTP request has started, during body decoding.
type passChangeBody struct {
	*strings.Reader
	passes *androidPasses
}

func (r passChangeBody) Read(buf []byte) (int, error) {
	r.passes.active = "replacement"
	return r.Reader.Read(buf)
}

func TestAndroidReviewerDispatchRace(t *testing.T) {
	service := &androidReviewer{androidChat: &androidChat{}}
	passes := &androidPasses{active: "run-b"}
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Conversations: service, Reviews: passes}, ControlDeps{})
	const base = "/api/v1/reviews/panel-b/conversation/"
	const guard = "?expectedRunId=run-b&expectedConversationId=panel-thread&expectedActiveBranchId=panel-thread%3Aroot"
	for _, test := range []struct {
		method, path, payload string
		want                  int
	}{
		{"POST", "messages" + guard, `{"text":"stale draft","clientMessageId":"once"}`, 409},
		{"PATCH", "settings" + guard, `{"model":"test"}`, 409},
		{"POST", "interrupt" + guard + "&expectedTurnId=turn&expectedProviderTurnId=provider", "", 409},
		{"POST", "interrupt" + guard + "&expectedTurnId=turn", "", 400},
		{"POST", "messages?expectedRunId=run-b", `{"text":"no conversation"}`, 400},
		{"PATCH", "settings" + guard + "&expectedRunId=other", `{"model":"test"}`, 400},
	} {
		passes.active = "run-b"
		req := httptest.NewRequest(test.method, base+test.path, passChangeBody{strings.NewReader(test.payload), passes})
		if test.payload == "" {
			passes.active = "replacement"
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != test.want || service.mutations != 0 {
			t.Fatalf("%s: %d mutations=%d %s", test.path, rec.Code, service.mutations, rec.Body)
		}
	}
}

func TestAndroidReviewerBranchChanged(t *testing.T) {
	service := &androidReviewer{androidChat: &androidChat{}}
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil,
		APIDeps{Conversations: service, Reviews: &androidPasses{active: "run-b"}}, ControlDeps{})
	const base = "/api/v1/reviews/panel-b/conversation/"
	const pass = "?expectedRunId=run-b&expectedConversationId=panel-thread"
	const old = pass + "&expectedActiveBranchId=previous"
	for _, test := range []struct {
		method, path, payload string
		want                  int
	}{
		{"POST", "messages" + old, `{"text":"stale draft","clientMessageId":"once"}`, 409},
		{"PATCH", "settings" + old, `{"model":"test"}`, 409},
		{"POST", "interrupt" + old + "&expectedTurnId=turn&expectedProviderTurnId=provider", "", 409},
		{"POST", "messages" + pass, `{"text":"missing branch"}`, 400},
		{"PATCH", "settings" + old + "&expectedActiveBranchId=another", `{"model":"test"}`, 400},
	} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(test.method, base+test.path, strings.NewReader(test.payload)))
		if rec.Code != test.want || service.mutations != 0 {
			t.Errorf("%s: %d mutations=%d %s", test.path, rec.Code, service.mutations, rec.Body)
		}
	}
}

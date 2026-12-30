package httpd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/config"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/httpd/controllers"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// A disposable provider behind the real HTTP handlers. Replaying a client ID
// acknowledges the existing turn, including when its first response was lost.
type androidChat struct {
	controllers.ConversationService
	mu         sync.Mutex
	store      *sqlite.Store
	model      string
	policy     domain.PermissionMode
	turns      []domain.ConversationTurn
	messages   []domain.ConversationMessage
	activities []domain.ConversationActivity
}

func (a *androidChat) ApprovalPolicy(ctx context.Context, id domain.SessionID, change *chat.ApprovalChange) (chat.ApprovalPolicy, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id == "blocked" {
		return chat.ApprovalPolicy{}, errors.Join(chat.ErrApprovalChanged, chat.ErrApprovalUnconfirmed)
	}
	view := chat.ApprovalPolicy{ConversationID: "thread", Harness: domain.HarnessCodex, Revision: strings.Repeat("c", 64), Modes: []domain.PermissionMode{"default", "accept-edits", "auto", "bypass-permissions"}}
	if id == "pending" {
		view.Harness = domain.HarnessClaudeCode
		view.Mode, view.Settings.ApprovalMode = "default", "auto"
		view.Modes, view.Unavailable = []domain.PermissionMode{"default"}, []domain.PermissionMode{"auto"}
		view.ConfirmationRequired = true
		return view, nil
	}
	if a.policy == "" {
		a.policy = "auto"
	}
	if change != nil {
		if id != "lab-1" || a.policy != "auto" || change.Revision != view.Revision {
			return chat.ApprovalPolicy{}, chat.ErrApprovalChanged
		}
		if change.ConfigID != "" || change.Value != "accept-edits" {
			return chat.ApprovalPolicy{}, ports.ErrChatConfigOptionInvalid
		}
		a.policy = "accept-edits"
	}
	if a.policy != "auto" {
		view.Revision = strings.Repeat("d", 64)
	}
	view.Mode = a.policy
	view.Settings = domain.ConversationSettings{Model: a.model, ApprovalMode: a.policy, ReasoningEffort: "high", PlanMode: true}
	if a.store != nil && id == "lab-1" {
		p, ok, err := a.store.GetProject(ctx, "lab")
		if err != nil || !ok {
			return chat.ApprovalPolicy{}, chat.ErrApprovalChanged
		}
		saved := p.PermissionDefaults()
		view.Project = &saved
		view.Settings.PlanMode = false
	}
	return view, nil
}

func (a *androidChat) WithProjectPolicy(ctx context.Context, id domain.SessionID, commit func(chat.ApprovalPolicy) error) error {
	v, err := a.ApprovalPolicy(ctx, id, nil)
	if err != nil {
		return err
	}
	return commit(v)
}

func (a *androidChat) SetTurnSettingsPreservingApproval(_ context.Context, _ domain.SessionID, settings domain.ConversationSettings) (domain.ConversationSettings, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	settings.ApprovalMode = a.policy
	return settings, nil
}

func TestAndroidApprovalContract(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	service := &androidChat{model: "river"}
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Conversations: service}, ControlDeps{})
	for _, test := range []struct {
		path, body string
		status     int
	}{
		{"config-options?approvalPolicy=true", "", 200},
		{"settings", `{"approvalRevision":"","approvalMode":"accept-edits"}`, 400},
		{"settings", `{"approvalRevision":"%s","model":"new","approvalMode":"accept-edits"}`, 400},
		{"config-options/model", `{"approvalRevision":"%s","value":"auto"}`, 400},
		{"config-options/mode", `{"approvalRevision":"%s","value":"build"}`, 400},
		{"settings", `{"approvalRevision":"%s","approvalMode":"accept-edits"}`, 200},
		{"settings", `{"approvalRevision":"%s","preserveApprovalMode":true,"approvalMode":"accept-edits"}`, 400},
		{"settings", `{"approvalRevision":"%s","approvalMode":"accept-edits"}`, 409},
		{"settings", `{"model":"river","fastMode":true,"approvalMode":"default","preserveApprovalMode":true}`, 200},
	} {
		method := http.MethodPatch
		if test.body == "" {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, "/api/v1/sessions/lab-1/conversation/"+test.path, strings.NewReader(strings.ReplaceAll(test.body, "%s", strings.Repeat("c", 64))))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != test.status {
			t.Errorf("%s: %d %s", test.path, rec.Code, rec.Body.String())
		}
		if rec.Code == 200 && method == http.MethodPatch && (!strings.Contains(rec.Body.String(), `"model":"river"`) || !strings.Contains(rec.Body.String(), `"approvalMode":"accept-edits"`)) {
			t.Fatal("lost model or policy")
		}
	}
	for _, req := range []*http.Request{
		httptest.NewRequest(http.MethodPatch, "/api/v1/sessions/blocked/conversation/config-options/mode", strings.NewReader(fmt.Sprintf(`{"approvalRevision":"%s","value":"bypassPermissions"}`, strings.Repeat("c", 64)))),
		httptest.NewRequest(http.MethodGet, "/api/v1/sessions/blocked/conversation/config-options?approvalPolicy=true", nil),
	} {
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != 409 || !strings.Contains(rec.Body.String(), `"code":"CHAT_APPROVAL_UNCONFIRMED"`) {
			t.Errorf("%s recovery: %d %s", req.Method, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/sessions/pending/conversation/config-options?approvalPolicy=true", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"confirmationRequired":true`) || !strings.Contains(rec.Body.String(), `"requested":"auto"`) {
		t.Fatalf("missing pending launch policy: %d %s", rec.Code, rec.Body.String())
	}
	if service.policy != "accept-edits" || len(service.messages) != 0 {
		t.Fatal("unexpected write")
	}
}

func (a *androidChat) ModelEffort(_ context.Context, id domain.SessionID, change *chat.ModelEffortChange) (chat.ModelEffort, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	revision := strings.Repeat("a", 64)
	if a.model != "" {
		revision = strings.Repeat("b", 64)
	}
	if change != nil {
		if change.Revision != revision {
			return chat.ModelEffort{}, chat.ErrModelEffortChanged
		}
		if change.Model == nil || *change.Model != "river" {
			return chat.ModelEffort{}, ports.ErrChatConfigOptionInvalid
		}
		a.model = *change.Model
		revision = strings.Repeat("b", 64)
	}
	return chat.ModelEffort{ConversationID: "thread", Model: a.model, Revision: revision, Models: []ports.ChatModel{{ID: "river"}}}, nil
}

func (a *androidChat) SnapshotPage(ctx context.Context, id domain.SessionID, before, after, limit int64) (chat.Snapshot, error) {
	s, err := a.Snapshot(ctx, id)
	s.Conversation.SessionID, s.Conversation.ProjectID = id, "lab"
	return s, err
}

func (a *androidChat) Snapshot(_ context.Context, id domain.SessionID) (chat.Snapshot, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := chat.Snapshot{SessionID: id, Mode: domain.SessionModeChat, Controller: ports.ChatControllerReady,
		Conversation: domain.ConversationRecord{ID: "thread", LatestSequence: int64(len(a.messages) + len(a.activities))},
		Activities:   append([]domain.ConversationActivity(nil), a.activities...),
		Messages:     append([]domain.ConversationMessage(nil), a.messages...), Turns: append([]domain.ConversationTurn(nil), a.turns...)}
	if a.active() != nil {
		s.Controller = ports.ChatControllerBusy
		s.Capabilities = ports.ChatCapabilities{ports.ChatCapabilitySteer: true}
	}
	return s, nil
}

func (a *androidChat) ResolveReviewed(_ context.Context, id domain.SessionID, request string, expected chat.InteractionReference, decision string, input *ports.ChatInputResponse) error {
	if id != "lab-1" || expected.ConversationID != "thread" || expected.ActivityID != "first" || expected.Revision != 2 {
		return ports.ErrChatRequestNotPending
	}
	if request == "acp:1" && input != nil && input.Action == "accept" && input.Content["trail"] == "north" ||
		request == "2" && input == nil && decision == "deny" {
		return nil
	}
	return ports.ErrChatDecisionNotOffered
}

func (a *androidChat) active() *domain.ConversationTurn {
	for i := range a.turns {
		if a.turns[i].State == domain.TurnStateRunning {
			return &a.turns[i]
		}
	}
	return nil
}

func (a *androidChat) Send(_ context.Context, id domain.SessionID, msg ports.ChatUserMessage) (domain.ConversationTurn, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id != "lab-1" || msg.ClientMessageID == "" {
		return domain.ConversationTurn{}, fmt.Errorf("missing task or client id")
	}
	for _, m := range a.messages {
		if m.ClientMessageID == msg.ClientMessageID {
			return domain.ConversationTurn{}, nil
		}
	}
	n := len(a.turns) + 1
	t := domain.ConversationTurn{ID: fmt.Sprint(n), State: domain.TurnStateRunning, ProviderTurnID: fmt.Sprint(n)}
	if a.active() != nil {
		t.State, t.ProviderTurnID = domain.TurnStateQueued, ""
		t.QueuedPrompt = &domain.QueuedPromptReference{MessageID: "m" + t.ID, Sequence: int64(n + len(a.activities))}
	}
	a.turns = append(a.turns, t)
	a.messages = append(a.messages, domain.ConversationMessage{ID: "m" + t.ID, TurnID: t.ID, Role: domain.MessageRoleUser, Origin: msg.Origin, Sequence: int64(n + len(a.activities)), ClientMessageID: msg.ClientMessageID, Text: msg.Text})
	return t, nil
}

func (a *androidChat) RecoverSteer(_ context.Context, id domain.SessionID, clientID string) (chat.SteerResult, error) {
	if id == "lab-1" && clientID == "guide" {
		return chat.SteerResult{ProviderTurnID: "1", ActivityID: "old"}, nil
	}
	return chat.SteerResult{}, chat.ErrSteerDeliveryUncertain
}

func (a *androidChat) PromoteReviewedTurn(_ context.Context, id domain.SessionID, source string, review chat.PromotionReview) (chat.PromoteQueuedTurnResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id != "lab-1" || source != "2" || len(a.turns) != 2 || a.turns[1].State != domain.TurnStateQueued || review.ConversationID != "thread" ||
		review.ActiveTurnID != "1" || review.ProviderTurnID != "1" || len(review.Prefix) != 1 || review.Prefix[0] != (chat.ReviewedPrompt{TurnID: "2", MessageID: "m2"}) {
		return chat.PromoteQueuedTurnResult{}, chat.ErrPromotionChanged
	}
	// Simulate a Desktop attachment large enough to exceed Android's response
	// limit even if the phone retries with a single-message page.
	image := []ports.ChatContent{{Type: "image", Name: "map.png", MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(make([]byte, 500<<10))}}
	detail, err := json.Marshal(map[string]any{"event": "steer", "sourceTurnId": source, "clientMessageId": a.messages[1].ClientMessageID,
		"text": a.messages[1].Text, "content": image, "providerInputContent": image})
	if err != nil {
		return chat.PromoteQueuedTurnResult{}, err
	}
	a.activities = []domain.ConversationActivity{{ID: "activity", TurnID: "1", Sequence: 2, Kind: domain.ActivityKindSystem, Status: domain.ActivityStatusCompleted, Detail: detail}}
	a.turns, a.messages = a.turns[:1], a.messages[:1]
	return chat.PromoteQueuedTurnResult{SourceTurnID: source, ProviderTurnID: "1", ActivityID: "activity"}, nil
}

func (a *androidChat) Steer(_ context.Context, _ domain.SessionID, _ ports.ChatUserMessage) (chat.SteerResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	active := a.active()
	if active == nil {
		return chat.SteerResult{}, chat.ErrNoActiveTurn
	}
	return chat.SteerResult{ProviderTurnID: active.ProviderTurnID}, nil
}

func (a *androidChat) Interrupt(context.Context, domain.SessionID) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	active := a.active()
	if active == nil {
		return chat.ErrNoActiveTurn
	}
	active.State = domain.TurnStateInterrupted
	return nil
}

func TestAndroidModelEffortContract(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Conversations: &androidChat{}}, ControlDeps{})
	for _, test := range []struct {
		body   string
		status int
	}{
		{`{"model":"river"}`, 400},
		{`{"revision":"%s","model":"river","approvalMode":"auto"}`, 400},
		{`{"revision":"%s","model":"river","configId":"mode"}`, 400},
		{`{"revision":"%s","model":"denied"}`, 400},
		{`{"revision":"%s","model":"river"}`, 200},
		{`{"revision":"%s","model":"river"}`, 409},
	} {
		body := strings.Replace(test.body, "%s", strings.Repeat("a", 64), 1)
		req := httptest.NewRequest(http.MethodPatch, "/api/v1/sessions/lab-1/conversation/model-effort", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != test.status {
			t.Errorf("patch %s: got %d, want %d", test.body, rec.Code, test.status)
		}
	}
}

func TestAndroidChatTwoClients(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Conversations: &androidChat{}}, ControlDeps{})
	client := func(name string) func(string, string, int) *httptest.ResponseRecorder {
		return func(path, body string, status int) *httptest.ResponseRecorder {
			verb := http.MethodGet
			if path != "" {
				verb = http.MethodPost
			}
			req := httptest.NewRequest(verb, "/api/v1/sessions/lab-1/conversation"+path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("User-Agent", name)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != status {
				t.Fatalf("%s %s returned %d", name, path, rec.Code)
			}
			return rec
		}
	}
	phone, desktop := client("phone"), client("desktop")
	phone("/inputs/acp%3A1/resolve", `{"expected":{"conversationId":"thread","activityId":"first","revision":2},"action":"accept","content":{"trail":"north"}}`, 204)
	phone("/approvals/2/resolve", `{"expected":{"conversationId":"thread","activityId":"first","revision":2},"decisionId":"deny"}`, 204)
	phone("/approvals/2/resolve", `{"expected":{"conversationId":"thread","activityId":"first","revision":1},"decisionId":"deny"}`, 409)
	const reply = `{"text":"Check both","clientMessageId":"one"}`
	const steer = `{"text":"North first","clientMessageId":"two"}`
	phone("/steer", steer, 409)
	phone("/messages", reply, 202)
	phone("/messages", reply, 202)
	for _, read := range []func(string, string, int) *httptest.ResponseRecorder{phone, desktop} {
		var snapshot controllers.ConversationSnapshotResponse
		if json.Unmarshal(read("", "", 200).Body.Bytes(), &snapshot) != nil || len(snapshot.Messages) != 1 || snapshot.Messages[0].ClientMessageID != "one" || len(snapshot.Capabilities) != 1 {
			t.Fatal("missing shared message or capability")
		}
	}
	desktop("/messages", `{"text":"Same reply","clientMessageId":"desk"}`, 202)
	const promote = "/turns/2/steer"
	const reviewed = `{"conversationId":"thread","activeTurnId":"1","providerTurnId":"1","prefix":[{"turnId":"2","messageId":"m2","revision":0}]}`
	phone(promote, "{}", 400)
	phone(promote, strings.Replace(reviewed, "m2", "other", 1), 409)
	phone(promote, reviewed, 202)
	desktop(promote, reviewed, 409)
	phone("/steer", steer, 202)
	desktop("/interrupt", "", 204)
	phone("/steer", steer, 409)
	phone("/messages", `{"text":"Continue","clientMessageId":"three"}`, 202)
	var snapshot controllers.ConversationSnapshotResponse
	if json.Unmarshal(desktop("", "", 200).Body.Bytes(), &snapshot) != nil || len(snapshot.Turns) != 2 || snapshot.Turns[0].State != "interrupted" || snapshot.Turns[1].State != "running" {
		t.Fatal("expected interrupted turn and follow-up")
	}
}

func TestAndroidGuardedResume(t *testing.T) {
	t.Setenv("AO_DATA_DIR", t.TempDir())
	router := NewRouterWithControl(config.Config{DataDir: t.TempDir()}, discardLogger(), nil, APIDeps{Sessions: &androidSessions{}}, ControlDeps{})
	for query, want := range map[string]int{"": 200, "?expectedOpenRevision=3": 200, "?expectedOpenRevision=2": 409, "?expectedOpenRevision=": 400, "?expectedOpenRevision=-1": 400, "?expectedOpenRevision=3&expectedOpenRevision=2": 400} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/sessions/lab-1/resume-agent"+query, nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("resume %q: %d want %d", query, rec.Code, want)
		}
	}
}

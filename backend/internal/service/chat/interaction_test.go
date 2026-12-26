package chat

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type interactionFixture struct {
	Store
	state    string
	row      domain.ConversationActivity
	recorded atomic.Int32
}

func (f *interactionFixture) GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error) {
	return domain.SessionRecord{Mode: domain.SessionModeChat}, true, nil
}
func (f *interactionFixture) InteractionState(context.Context, domain.SessionRecord) (string, error) {
	return f.state, nil
}
func (f *interactionFixture) PendingInteraction(_ context.Context, conv, request string) (domain.ConversationActivity, error) {
	if conv != "thread" || request != f.row.RequestID {
		return domain.ConversationActivity{}, nil
	}
	return f.row, nil
}
func (f *interactionFixture) HasPendingConversationInteractions(context.Context, string) (bool, error) {
	return true, nil
}
func (f *interactionFixture) ResolveApproval(context.Context, string, string, string, time.Time) error {
	f.recorded.Add(1)
	return nil
}

type singleRequest struct {
	ports.ChatConversation
	resolved atomic.Bool
}

func (p *singleRequest) ResolveRequest(context.Context, string, ports.ChatDecision) error {
	if !p.resolved.CompareAndSwap(false, true) {
		return ports.ErrChatRequestNotPending
	}
	return nil
}

func TestAndroidReviewedInteraction(t *testing.T) {
	f := &interactionFixture{state: "available", row: domain.ConversationActivity{
		ID: "first", Revision: 2, RequestID: "1", Kind: domain.ActivityKindApproval, Status: domain.ActivityStatusPending,
		Detail: []byte(`{"protocol":"acp","toolKind":"execute","input":{"command":"pwd","cwd":"/work"},"decisions":[{"id":"ok","kind":"allow_once"},{"id":"wide","kind":"allow_always"}]}`),
	}}
	p := &singleRequest{}
	c := &Controller{sessionID: "task", conversation: domain.ConversationRecord{ID: "thread"}, conv: p, store: f, now: time.Now}
	s := &Service{store: f, sessions: f, controllers: map[domain.SessionID]*Controller{"task": c}}
	ref := InteractionReference{ConversationID: "thread", ActivityID: "first", Revision: 2}
	phone := func() error { return s.ResolveReviewed(t.Context(), "task", "1", ref, "ok", nil) }
	for _, state := range []string{"workflow", "queue_hold", "checkpoint", "blocked", "transition"} {
		f.state = state
		if !errors.Is(phone(), domain.ErrTaskAgentReadOnly) {
			t.Fatal(state)
		}
	}
	f.state = "available"
	if !errors.Is(s.ResolveReviewed(t.Context(), "task", "1", ref, "wide", nil), ports.ErrChatDecisionNotOffered) {
		t.Fatal("persistent permission passed")
	}
	for _, stale := range []InteractionReference{{"other", "first", 2}, {"thread", "second", 2}, {"thread", "first", 1}} {
		if !errors.Is(s.ResolveReviewed(t.Context(), "task", "1", stale, "ok", nil), ports.ErrChatRequestNotPending) {
			t.Fatal("stale review passed")
		}
	}
	results := make(chan error, 2)
	go func() { results <- phone() }()
	go func() { results <- s.Resolve(t.Context(), "task", "1", ports.ChatDecision{ID: "ok"}) }()
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || f.recorded.Load() != 1 {
		t.Fatalf("two clients: %v, %v", a, b)
	}
	// Even with the same provider request number and an available provider,
	// the old phone reference cannot answer its replacement.
	f.row.ID = "second"
	p.resolved.Store(false)
	if !errors.Is(phone(), ports.ErrChatRequestNotPending) || p.resolved.Load() {
		t.Fatal("replacement resolved")
	}
}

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
	state     string
	row       domain.ConversationActivity
	recorded  atomic.Int32
	afterRead func()
	asleep    *time.Time
}

func (f *interactionFixture) GetSession(context.Context, domain.SessionID) (domain.SessionRecord, bool, error) {
	return domain.SessionRecord{Mode: domain.SessionModeChat, HibernatedAt: f.asleep}, true, nil
}
func (f *interactionFixture) InteractionState(context.Context, domain.SessionRecord) (string, error) {
	return f.state, nil
}
func (f *interactionFixture) PendingInteraction(_ context.Context, conv, request string) (domain.ConversationActivity, error) {
	if conv != "thread" || request != f.row.RequestID {
		return domain.ConversationActivity{}, nil
	}
	row := f.row
	if f.afterRead != nil {
		f.afterRead()
	}
	return row, nil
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
	token    string
}

func (p *singleRequest) ResolveRequest(_ context.Context, _ string, d ports.ChatDecision) error {
	return p.consume(d.InteractionToken)
}

func (p *singleRequest) ResolveInput(_ context.Context, _ string, r ports.ChatInputResponse) error {
	return p.consume(r.InteractionToken)
}

func (p *singleRequest) consume(token string) error {
	if token != "" && token != p.token {
		return ports.ErrChatRequestNotPending
	}
	if !p.resolved.CompareAndSwap(false, true) {
		return ports.ErrChatRequestNotPending
	}
	return nil
}

func TestAndroidReviewedInteraction(t *testing.T) {
	f := &interactionFixture{state: "available", row: domain.ConversationActivity{
		ID: "first", Revision: 2, RequestID: "1", Kind: domain.ActivityKindApproval, Status: domain.ActivityStatusPending,
		Detail: []byte(`{"interactionToken":"A","protocol":"acp","toolKind":"execute","input":{"command":"pwd","cwd":"/work"},"decisions":[{"id":"ok","kind":"allow_once"},{"id":"wide","kind":"allow_always"}]}`),
	}}
	p := &singleRequest{token: "A"}
	c := &Controller{pendingTurnID: "turn", state: ports.ChatControllerBusy, sessionID: "task", conversation: domain.ConversationRecord{ID: "thread"}, conv: p, store: f, now: time.Now}
	s := &Service{gates: make(map[domain.ConversationOwner]controllerGate), store: f, sessions: f, controllers: map[domain.SessionID]*Controller{"task": c}}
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
	t.Run("sleeping", func(t *testing.T) {
		now := time.Now()
		f.asleep = &now
		defer func() { f.asleep = nil }()
		if err := phone(); !errors.Is(err, ports.ErrChatRequestNotPending) || p.resolved.Load() {
			t.Fatalf("sleeping: %v", err)
		}
	})
	t.Run("fenced", func(t *testing.T) {
		release, err := s.FenceTaskStop(t.Context(), "task")
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if err := phone(); !errors.Is(err, ErrControllerHandoff) || p.resolved.Load() {
			t.Fatalf("response during hold: %v", err)
		}
	})
	for _, form := range []bool{false, true} {
		name := "approval"
		if form {
			name = "input"
		}
		t.Run(name+" replaced after read", func(t *testing.T) {
			old := f.row
			defer func() {
				f.row = old
				f.afterRead = nil
				p.token = "A"
				p.resolved.Store(false)
				f.recorded.Store(0)
			}()
			var response *ports.ChatInputResponse
			decision := "ok"
			if form {
				f.row.Kind = domain.ActivityKindUserInput
				f.row.Detail = []byte(`{"inputMode":"form","interactionToken":"A"}`)
				response = &ports.ChatInputResponse{Action: ports.ChatInputActionAccept}
				decision = ""
			}
			p.resolved.Store(false)
			f.afterRead = func() {
				if release, err := s.FenceTaskStop(t.Context(), "task"); !errors.Is(err, ErrControllerHandoff) {
					if release != nil {
						release()
					}
					t.Fatalf("lost operation lease: %v", err)
				}
				// Desktop answers A and a new callback parks under the same ID.
				if form {
					if err := s.ResolveInput(t.Context(), "task", "1", *response); err != nil {
						t.Fatal(err)
					}
				} else if err := s.Resolve(t.Context(), "task", "1", ports.ChatDecision{ID: "ok"}); err != nil {
					t.Fatal(err)
				}
				p.token = "B"
				p.resolved.Store(false)
				f.row.Revision++
			}
			err := s.ResolveReviewed(t.Context(), "task", "1", ref, decision, response)
			if !errors.Is(err, ports.ErrChatRequestNotPending) || p.resolved.Load() || f.recorded.Load() != 1 {
				t.Fatalf("replacement consumed: %v", err)
			}
		})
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

func TestAndroidReviewerInteraction(t *testing.T) {
	f := &interactionFixture{row: domain.ConversationActivity{
		ID: "first", Revision: 2, RequestID: "0", Kind: domain.ActivityKindApproval, Status: domain.ActivityStatusPending,
		Detail: []byte(`{"interactionToken":"A","protocol":"acp","toolKind":"execute","input":{"command":"pwd","cwd":"/work"},"decisions":[{"id":"ok","kind":"allow_once"}]}`),
	}}
	p := &singleRequest{token: "A"}
	c := &Controller{pendingTurnID: "turn", state: ports.ChatControllerBusy, reviewID: "slot", conversation: domain.ConversationRecord{ID: "thread"}, conv: p, store: f, now: time.Now}
	s := &Service{store: f, ownerControllers: map[domain.ConversationOwner]*Controller{domain.ReviewConversationOwner("slot"): c}}
	ref := InteractionReference{ConversationID: "thread", ActivityID: "first", Revision: 2}
	resolve := func() error { return s.ResolveReviewedForReview(t.Context(), "slot", "0", ref, "ok", nil) }
	if err := s.ResolveReviewedForReview(t.Context(), "other", "0", ref, "ok", nil); !errors.Is(err, ErrNoController) {
		t.Fatalf("wrong review: %v", err)
	}
	f.afterRead = func() { p.token = "B" }
	if err := resolve(); !errors.Is(err, ports.ErrChatRequestNotPending) || p.resolved.Load() {
		t.Fatalf("reused callback: %v", err)
	}
	f.afterRead = nil
	p.token = "A"
	if err := resolve(); err != nil || !p.resolved.Load() {
		t.Fatalf("resolution: %v", err)
	}
}

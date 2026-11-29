package sessionmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type outgoingAttemptStore struct {
	*fakeStore
	state        string
	metadata     *domain.MessageMetadata
	failures     []string
	reservations int
}

func (s *outgoingAttemptStore) ReserveNativeOutgoing(_ context.Context, _ domain.SessionID, _, _, _ string, m *domain.MessageMetadata, _ time.Time) (string, error) {
	s.reservations++
	s.metadata = m
	return s.state, nil
}
func (s *outgoingAttemptStore) FailNativeOutgoing(_ context.Context, _ domain.SessionID, _, state, _ string, _ time.Time) error {
	s.failures = append(s.failures, state)
	return nil
}

func TestNativeOutgoingManagerRequiresExactAcceptance(t *testing.T) {
	store := &outgoingAttemptStore{fakeStore: newFakeStore()}
	store.sessions["sender"] = domain.SessionRecord{ID: "sender", DisplayName: "Author"}
	store.sessions["target"] = domain.SessionRecord{ID: "target", Mode: domain.SessionModeTUI, DisplayName: "Target", Metadata: domain.SessionMetadata{RuntimeLaunchID: "launch"}}
	m := New(Deps{Store: store})
	opts := ports.MessageDeliveryOptions{SenderSessionID: "sender", Purpose: domain.MessagePurpose{Intent: domain.MessageIntentGuidance}}
	_, finish, _, duplicate, err := m.reserveNativeOutgoing(t.Context(), "target", "original", "stable", opts)
	if err != nil || duplicate || store.metadata.Recipient.SessionID != "target" || store.metadata.Intent != domain.MessageIntentGuidance {
		t.Fatalf("reserve=%v %v %+v", duplicate, err, store.metadata)
	}
	finish(nil, true)
	if len(store.failures) != 0 {
		t.Fatal("command success manufactured an outcome")
	}
	finish(ErrComposerBusy, false)
	finish(context.DeadlineExceeded, true)
	if len(store.failures) != 2 || store.failures[0] != "failed" || store.failures[1] != "unconfirmed" {
		t.Fatalf("failures=%v", store.failures)
	}
	// A quoted/generated-looking body is still a real send at this boundary.
	beforeEnvelope := store.reservations
	store.state = "sent"
	if err := m.send(t.Context(), "target", domain.WrapSessionDelivery("quoted-id", "quoted body"), "quoted-send", opts); err != nil || store.reservations != beforeEnvelope+1 {
		t.Fatalf("envelope-like body bypassed recording: %v", err)
	}
	store.state = "unconfirmed"
	// No messenger/runtime is configured: a replay must return before either.
	if err := m.send(t.Context(), "target", "original", "stable", opts); !errors.Is(err, ErrDeliveryUnconfirmed) {
		t.Fatalf("uncertain replay=%v", err)
	}
	store.state = "sent"
	if err := m.send(t.Context(), "target", "original", "stable", opts); err != nil {
		t.Fatalf("accepted replay=%v", err)
	}
	before := store.reservations
	opts.AuthoredByUser = true
	if _, _, _, _, err := m.reserveNativeOutgoing(t.Context(), "target", "human", "other", opts); err != nil || store.reservations != before {
		t.Fatal("human send became agent activity")
	}
}

func TestInitialPromptMetadataUsesActualParentAndChild(t *testing.T) {
	store := newFakeStore()
	store.sessions["parent"] = domain.SessionRecord{ID: "parent", DisplayName: "Parent"}
	m := New(Deps{Store: store})
	child := domain.SessionRecord{ID: "actual-child", DisplayName: "Child"}
	metadata := m.initialMessageMetadata(t.Context(), ports.SpawnConfig{ParentSessionID: "parent"}, child)
	if metadata == nil || metadata.Recipient.SessionID != child.ID || metadata.Intent != domain.MessageIntentTaskStartRequest || metadata.Sender.SessionID != "parent" {
		t.Fatalf("metadata=%+v", metadata)
	}
	for _, cfg := range []ports.SpawnConfig{{}, {ParentSessionID: "parent", CoordinationRequestID: "tracked"}, {TaskParentID: "parent"}} {
		if m.initialMessageMetadata(t.Context(), cfg, child) != nil {
			t.Fatalf("invented sender/duplicated tracked request: %+v", cfg)
		}
	}
}

package chat

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type sideCompactionReceiptConversation struct {
	recoveredSideTestConversation
	ackStarted chan string
	allowAck   chan struct{}
	ackErr     error
}

func (*sideCompactionReceiptConversation) Capabilities() ports.ChatCapabilities {
	return ports.ChatCapabilities{ports.ChatCapabilityCompaction: true}
}

func (c *sideCompactionReceiptConversation) Compact(context.Context) (ports.ChatCompactionResult, error) {
	c.mu.Lock()
	c.sent++
	c.acked = false
	c.mu.Unlock()
	c.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: "compaction",
		ProviderEventID: "receipt", TurnState: domain.TurnStateCompleted}
	return ports.ChatCompactionResult{}, nil
}

func (c *sideCompactionReceiptConversation) AcknowledgeProviderEvent(ctx context.Context, id string) error {
	c.ackStarted <- id
	select {
	case <-c.allowAck:
	case <-ctx.Done():
		return ctx.Err()
	}
	if c.ackErr != nil {
		return c.ackErr
	}
	return c.deferredSideTestConversation.AcknowledgeProviderEvent(ctx, id)
}

func TestSideCompactionAcknowledgesReceiptBeforeDispatch(t *testing.T) {
	for _, failAck := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "ack failure"}[failAck], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			svc := New(Options{AppRunID: "run", Sessions: sideSessionReader{}})
			now := time.Now().UTC()
			if _, err := svc.sides.store.ClaimSideLaunch(ctx, "run", now); err != nil {
				t.Fatal(err)
			}
			side := domain.SideConversation{PolicyVersion: 1, ID: "side", SessionID: "session", AppRunID: "run", Generation: "g", State: "ready"}
			if _, _, err := svc.sides.store.CreateSideConversation(ctx, side); err != nil {
				t.Fatal(err)
			}
			conv := &sideCompactionReceiptConversation{ackStarted: make(chan string, 1), allowAck: make(chan struct{})}
			conv.events = make(chan ports.ChatEvent, 1)
			conv.acknowledged = make(chan string, 1)
			if failAck {
				conv.ackErr = errors.New("host receipt acknowledgement failed")
			}
			runtime := &sideRuntime{side: side, conv: conv}
			svc.sides.runtimes[side.ID] = runtime
			done := make(chan struct{})
			go func() { svc.sides.consumeEvents(ctx, runtime); close(done) }()
			defer func() { cancel(); <-done }()
			if _, err := svc.CompactSideChat(ctx, side.SessionID, side.ID); err != nil {
				t.Fatal(err)
			}
			select {
			case id := <-conv.ackStarted:
				if id != "receipt" {
					t.Fatalf("acknowledgement ID = %q", id)
				}
			case <-time.After(time.Second):
				t.Fatal("compaction receipt was not acknowledged")
			}
			runtime.mu.Lock()
			compacting := runtime.compacting
			runtime.mu.Unlock()
			if !compacting {
				t.Fatal("dispatch unblocked before acknowledgement")
			}
			close(conv.allowAck)
			select {
			case <-svc.sides.wake:
			case <-time.After(time.Second):
				t.Fatal("compaction did not settle")
			}
			runtime.mu.Lock()
			blocked, compacting := runtime.dispatchBlocked, runtime.compacting
			runtime.mu.Unlock()
			if compacting || blocked != failAck {
				t.Fatalf("compacting=%v blocked=%v, want false/%v", compacting, blocked, failAck)
			}
			if failAck {
				stored, err := svc.sides.store.SideConversation(ctx, side.ID)
				if err != nil || stored.State != "failed" || stored.ErrorMessage == "" {
					t.Fatalf("ack failure not surfaced: %#v, %v", stored, err)
				}
			} else if _, err := conv.SendTurn(ctx, ports.ChatUserMessage{Text: "next question"}); err != nil {
				t.Fatalf("next prompt rejected after compaction: %v", err)
			}
		})
	}
}

func TestSideAutoCompactionSettlesWhileTurnKeepsRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	svc := New(Options{AppRunID: "run", Sessions: sideSessionReader{}, NewID: func() string { return "compaction-activity" }})
	store := svc.sides.store
	now := time.Now().UTC()
	if _, err := store.ClaimSideLaunch(ctx, "run", now); err != nil {
		t.Fatal(err)
	}
	side := domain.SideConversation{PolicyVersion: 1, ID: "side", SessionID: "session", AppRunID: "run", Generation: "g", State: "ready"}
	if _, _, err := store.CreateSideConversation(ctx, side); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReserveSideTurn(ctx, domain.SideTurn{ID: "turn", SideID: side.ID, Text: "Continue working", CreatedAt: now}, "run"); err != nil {
		t.Fatal(err)
	}
	turn, _, claimed, err := store.ClaimNextSideTurn(ctx, "run", nil, now)
	if err != nil || !claimed {
		t.Fatalf("claim side turn: %v, %v", claimed, err)
	}
	conv := &recoveredSideTestConversation{events: make(chan ports.ChatEvent, 2)}
	runtime := &sideRuntime{side: side, conv: conv, activeTurnID: turn.ID, providerTurnID: "provider-turn",
		activityIDs: map[string]string{}, activityText: map[string]string{}}
	done := make(chan struct{})
	go func() { svc.sides.consumeEvents(ctx, runtime); close(done) }()
	defer func() { cancel(); <-done }()
	awaitActivity := func(status string) domain.SideActivity {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			activities := store.SideActivities(side.ID, []string{turn.ID})
			if len(activities) == 1 && activities[0].Status == status {
				return activities[0]
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("wanted one %s compaction activity, got %+v", status, store.SideActivities(side.ID, []string{turn.ID}))
		return domain.SideActivity{}
	}
	conv.events <- ports.ChatEvent{Kind: ports.ChatEventActivityStarted, ProviderTurnID: "provider-turn", ProviderItemID: "cc-1",
		ActivityKind: domain.ActivityKindSystem, ActivityStatus: domain.ActivityStatusRunning,
		Summary: "Compacting conversation history", Detail: []byte(`{"event":"compaction.started"}`)}
	started := awaitActivity("running")
	conv.events <- ports.ChatEvent{Kind: ports.ChatEventCompacted, ProviderTurnID: "provider-turn", ProviderItemID: "cc-1",
		Detail: []byte(`{"tokensReclaimed":100}`)}
	completed := awaitActivity("completed")
	if completed.ID != started.ID || completed.Summary != "Compacted the conversation history" {
		t.Fatalf("completion did not update the original compaction: %+v", completed)
	}
	var detail map[string]any
	if err := json.Unmarshal(completed.Detail, &detail); err != nil || detail["event"] != "compaction" || detail["tokensReclaimed"] != float64(100) {
		t.Fatalf("completion detail = %s, %v", completed.Detail, err)
	}
	storedTurn, err := store.SideTurn(ctx, side.ID, turn.ID)
	if err != nil || storedTurn.State != "running" {
		t.Fatalf("compaction ended the enclosing turn: %+v, %v", storedTurn, err)
	}
}

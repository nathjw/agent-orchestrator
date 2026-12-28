package workqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite"
)

// Model a provider that has accepted input and emitted partial output, while
// its send call still waits for delivery acknowledgement. Closing it during that
// call reproduces Chat's failed-send settlement after interrupted cleanup.
type blockedQueueDelivery struct {
	store            *sqlite.Store
	conversation     string
	entered, release chan struct{}
	stopped          chan struct{}
}

func (m *blockedQueueDelivery) Submit(ctx context.Context, target domain.SessionID, text, key string, _ domain.SessionID, metadata *domain.MessageMetadata) error {
	now := time.Now().UTC()
	if _, err := m.store.AppendUserMessage(ctx, m.conversation, target, "delivery-generation", domain.ConversationMessage{
		ID: "delivery-message", Text: text, ClientMessageID: key, Origin: domain.MessageOriginAutomation,
	}, "delivery-turn", now); err != nil {
		return err
	}
	if err := m.store.BindTurnToProvider(ctx, "delivery-turn", "provider-turn", now); err != nil {
		return err
	}
	if err := m.store.AppendAssistantDelta(ctx, m.conversation, "reply", "provider-turn", "retained partial output", "reply-message", now); err != nil {
		return err
	}
	close(m.entered)
	select {
	case <-m.release:
		return nil
	case <-m.stopped:
		err := errors.New("provider closed during delivery")
		if settleErr := m.store.SettleTurn(ctx, m.conversation, "provider-turn", domain.TurnStateFailed, err.Error(), time.Now().UTC()); settleErr != nil {
			return settleErr
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (*blockedQueueDelivery) Steer(context.Context, domain.SessionID, string, string, domain.SessionID, bool, *domain.MessageMetadata) (string, error) {
	return "", errors.New("unexpected steer")
}

type queueDeliveryRuntime struct {
	*fakeRuntime
	coordination *coordination.Service
	delivery     *blockedQueueDelivery
	stopOnce     sync.Once
}

func (r *queueDeliveryRuntime) Starting(ctx context.Context, item domain.WorkQueueItem) (bool, error) {
	return (SessionRuntime{Store: r.delivery.store, Coordination: r.coordination}).Starting(ctx, item)
}

func (r *queueDeliveryRuntime) Work(ctx context.Context, id string) (domain.CoordinationWork, bool, error) {
	return r.delivery.store.GetCoordinationWork(ctx, id)
}

func (r *queueDeliveryRuntime) Stop(ctx context.Context, item domain.WorkQueueItem, generation int64) error {
	_, err := r.delivery.store.CleanupOwnedControllerWork(ctx, item.LeadSessionID, r.delivery.conversation, "delivery-generation", true, time.Now().UTC())
	if err == nil {
		r.stopOnce.Do(func() { close(r.delivery.stopped) })
		return r.fakeRuntime.Stop(ctx, item, generation)
	}
	return err
}

func (r *queueDeliveryRuntime) Cancel(ctx context.Context, item string) error {
	return r.delivery.store.CancelWorkQueueRequests(ctx, item, time.Now().UTC())
}

func TestPauseAndCancelWaitForRetainedLeadDelivery(t *testing.T) {
	for _, phase := range []string{"pending", "dispatching"} {
		for _, action := range []string{"pause", "cancel"} {
			t.Run(phase+"/"+action, func(t *testing.T) {
				s, st, base := fixture(t)
				i := add(t, s, "retained-delivery", view(t, s).Lanes[0].ID)
				start(t, s)
				sweep(t, s, 3)
				i = read(t, s, i.ID)
				var caller, lead domain.SessionID
				for index := range 2 {
					record, err := st.CreateSession(t.Context(), domain.SessionRecord{ProjectID: "p", Kind: domain.KindWorker,
						Harness: domain.HarnessCodex, Mode: domain.SessionModeChat, Activity: domain.Activity{State: domain.ActivityIdle},
						CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()})
					if err != nil {
						t.Fatal(err)
					}
					if index == 0 {
						caller = record.ID
					} else {
						lead = record.ID
					}
				}
				conversation, err := st.CreateConversation(t.Context(), "delivery-conversation", domain.ConversationScopeSession, "p", lead, time.Now().UTC())
				if err != nil {
					t.Fatal(err)
				}
				if err := st.ClaimChatControllerGeneration(t.Context(), lead, "delivery-generation"); err != nil {
					t.Fatal(err)
				}
				i.LeadSessionID, i.OrchestratorID = lead, caller
				if err := st.UpdateWorkQueueItem(t.Context(), i); err != nil {
					t.Fatal(err)
				}
				base.leads[i.ID] = domain.SessionRecord{ID: i.LeadSessionID, ClientRequestCommitted: true}
				// These are the durable states left by Stop during spawn and a
				// deferred dispatch: both retain the existing lead and input ID.
				id := domain.WorkQueueLeadRequestID(i.ID)
				input := coordination.Input{RequestID: id, CallerSessionID: caller, Operation: "spawn", Message: "saved assignment",
					NotificationPolicy: "on-completion", Spawn: &coordination.SpawnSpec{ProjectID: "p", TaskType: domain.TaskPlanning, Prompt: "saved assignment"}}
				payload, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				hash := sha256.Sum256(payload)
				_, _, err = st.ReserveCoordinationWork(t.Context(), domain.CoordinationWork{ID: id, RequestHash: hex.EncodeToString(hash[:]), PayloadJSON: string(payload),
					CallerSessionID: caller, TargetSessionID: i.LeadSessionID, TargetMode: domain.SessionModeChat, Operation: "spawn", WakeState: "pending", CreatedAt: time.Now().UTC()})
				if err != nil {
					t.Fatal(err)
				}
				if phase == "dispatching" {
					if started, err := st.BeginCoordinationDispatch(t.Context(), id, domain.SessionModeChat, "", time.Now().UTC()); err != nil || !started {
						t.Fatalf("deferred dispatch: %v %v", started, err)
					}
				}
				delivery := &blockedQueueDelivery{store: st, conversation: conversation.ID, entered: make(chan struct{}), release: make(chan struct{}), stopped: make(chan struct{})}
				coordinator := coordination.New(coordination.Deps{Store: st, Messenger: delivery, HoldWork: s.HoldWork})
				rt := &queueDeliveryRuntime{fakeRuntime: base, coordination: coordinator, delivery: delivery}
				s.d.Runtime = rt
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				done := make(chan struct{})
				var processErr error
				go func() { processErr = coordinator.Process(ctx, id); close(done) }()
				var releaseOnce sync.Once
				release := func() { releaseOnce.Do(func() { close(delivery.release) }) }
				defer func() { release(); <-done }()
				select {
				case <-delivery.entered:
				case <-done:
					t.Fatalf("delivery ended before blocking: %v", processErr)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if action == "pause" {
					_, err = s.SetRunning(ctx, "p", view(t, s).Queue.Revision, false)
				} else {
					i = read(t, s, i.ID)
					err = s.Cancel(ctx, "p", i.ID, i.Revision)
				}
				if err != nil {
					t.Fatal(err)
				}
				sweep(t, s, 2)
				if rt.stops != 0 {
					<-done
					turn, _ := st.TurnByID(ctx, "delivery-turn")
					t.Fatalf("shutdown raced blocked delivery and overwrote its interruption: %+v", turn)
				}
				waiting := read(t, s, i.ID)
				if waiting.Phase != "stopping" || waiting.Error != "" {
					t.Fatalf("blocked delivery did not retain the lane quietly: %+v", waiting)
				}
				turn, err := st.TurnByID(ctx, "delivery-turn")
				if err != nil || turn.State != domain.TurnStateRunning || turn.ErrorMessage != "" {
					t.Fatalf("blocked delivery settled prematurely: %+v %v", turn, err)
				}
				release()
				<-done
				if processErr != nil {
					t.Fatal(processErr)
				}
				sweep(t, s, 2)
				settled := read(t, s, i.ID)
				if rt.stops != 1 || settled.Error != "" || settled.LeadSessionID != i.LeadSessionID {
					t.Fatalf("delivery did not stop once with its retained lead: %+v stops=%d", settled, rt.stops)
				}
				if action == "pause" && settled.Phase != "paused" || action == "cancel" && settled.Outcome != "cancelled" {
					t.Fatalf("wrong final %s state: %+v", action, settled)
				}
				turn, err = st.TurnByID(ctx, "delivery-turn")
				if err != nil || turn.State != domain.TurnStateInterrupted || turn.ErrorMessage != "" {
					t.Fatalf("intentional shutdown became a failed send: %+v %v", turn, err)
				}
				snapshot, err := st.LoadConversationSnapshot(ctx, conversation.ID)
				if err != nil {
					t.Fatal(err)
				}
				if len(snapshot.Messages) != 2 || snapshot.Messages[1].Text != "retained partial output" || snapshot.Messages[1].Streaming {
					t.Fatalf("partial output was lost or left streaming: %+v", snapshot.Messages)
				}
				if err := coordinator.Process(ctx, id); err != nil {
					t.Fatal(err)
				}
				request, _, err := st.GetCoordinationWork(ctx, id)
				if err != nil || request.Outcome == "failed" || action == "pause" && request.Phase != "running" || action == "cancel" && request.Outcome != "cancelled" {
					t.Fatalf("pause/cancel lost the requested turn: %+v %v", request, err)
				}
				sweep(t, s, 3)
				starting, err := rt.Starting(t.Context(), i)
				if got := read(t, s, i.ID); err != nil || got.Revision != settled.Revision || rt.stops != 1 || starting {
					t.Fatalf("settled receipt processing churned the item: %+v", got)
				}
			})
		}
	}
}

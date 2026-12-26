package workflow

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/dispatch"
	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	chatsvc "github.com/aoagents/agent-orchestrator/backend/internal/service/chat"
	"github.com/aoagents/agent-orchestrator/backend/internal/service/coordination"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/gen"
	"github.com/aoagents/agent-orchestrator/backend/internal/storage/sqlite/store"
	"github.com/stretchr/testify/require"
)

// Interrupt the controller after the SQLite reservation commits and before
// dispatch can record provider input. The second claim uses the ordinary path.
type drainClaimStore struct {
	*store.Store
	afterClaim func()
	failLookup atomic.Bool
}

func (s *drainClaimStore) ClaimQueuedBatch(ctx context.Context, conversation string, send bool, limit int, now time.Time) ([]domain.QueuedTurn, error) {
	batch, err := s.Store.ClaimQueuedBatch(ctx, conversation, send, limit, now)
	if err == nil && send && s.afterClaim != nil {
		s.afterClaim()
		s.afterClaim = nil
	}
	return batch, err
}

func (s *drainClaimStore) GetSession(ctx context.Context, id domain.SessionID) (domain.SessionRecord, bool, error) {
	if s.failLookup.Load() {
		return domain.SessionRecord{}, false, errors.New("session lookup interrupted")
	}
	return s.Store.GetSession(ctx, id)
}

// Exercise the real background wake and controller drain. A human prompt is
// waiting behind the assignment even if the first provider send is refused.
func TestWorkflowAgentChatDrain(t *testing.T) {
	for _, scenario := range []string{"lead", "child", "restart", "lost wake", "interrupted", "after claim", "update gate", "lookup", "provider error", "settings", "superseded"} {
		t.Run(scenario, func(t *testing.T) {
			h, a, claim := claimedReader(t)
			h.Agents.(*controlledAgents).queueOnly = true
			must(t, h.perform(h.ctx, claim, a))
			w := h.delivery(claim)
			id := w.TargetSessionID
			require.Equal(t, "running", w.Phase)
			child, found, err := h.Store.GetSession(h.ctx, id)
			must(t, err)
			require.True(t, found)
			ok, err := h.Store.SetSessionHibernated(h.ctx, id, child.Revision, &h.now)
			must(t, err)
			require.True(t, ok)
			pause := domain.CooperativePause{ID: "pause", TargetSessionID: h.id.Root, CallerSessionID: id, Checkpoint: "before send", Reason: "wait", CreatedAt: h.now}
			if scenario == "child" {
				pause.TargetSessionID, pause.CallerSessionID = id, h.id.Root
			}
			if scenario == "lead" || scenario == "child" || scenario == "restart" || scenario == "lost wake" {
				_, err = h.Store.ReserveCooperativePause(h.ctx, pause)
				must(t, err)
			}
			leadTurn := func(turn string, state domain.TurnState) {
				_, err := h.Store.AppendUserMessage(h.ctx, "lead-chat", h.id.Root, "gen", domain.ConversationMessage{ID: "msg-" + turn, ClientMessageID: turn, Origin: domain.MessageOriginHuman, Text: "Continue"}, turn, h.now)
				must(t, err)
				must(t, h.Store.BindTurnToProvider(h.ctx, turn, turn, h.now))
				must(t, h.Store.SettleTurnByID(h.ctx, turn, state, "", h.now))
			}
			if scenario == "interrupted" {
				_, err := h.Store.CreateConversation(h.ctx, "lead-chat", domain.ConversationScopeSession, "project", h.id.Root, h.now)
				must(t, err)
				must(t, h.Store.ClaimChatControllerGeneration(h.ctx, h.id.Root, "gen"))
				leadTurn("lead", domain.TurnStateInterrupted)
			}
			h.restart()
			db := &drainClaimStore{Store: h.Store}
			p := openingServiceWithStore(t, h, db)
			switch scenario {
			case "update gate":
				p.chat.DispatchGate = &dispatch.Gate{}
				db.afterClaim = func() { p.chat.DispatchGate.Pause() }
			case "lookup":
				db.afterClaim = func() { db.failLookup.Store(true) }
			case "provider error":
				// The same error after SendTurn receives the prompt is uncertain.
				p.sendErr = dispatch.ErrPaused
			}
			checked := make(chan struct{}, 1)
			insertPause := scenario == "after claim"
			h.Store.SetWorkflowTurnAdmission(func(ctx context.Context, q *gen.Queries, key, turn string, settings *ports.ChatTurnSettings) (bool, error) {
				admitted, err := h.AdmitAgentTurn(ctx, q, key, turn, settings)
				if insertPause && settings == nil && admitted {
					insertPause = false
					// Place a hold exactly between claim and provider input.
					err = q.InsertCooperativePause(ctx, gen.InsertCooperativePauseParams{ID: pause.ID, CallerSessionID: string(id), TargetSessionID: string(h.id.Root), ResumeDeliveryID: "resume", CreatedAt: h.now, UpdatedAt: h.now})
				}
				if scenario == "superseded" && admitted && settings == nil {
					err = q.RetireWorkflowCommand(ctx, claim.Effect.Key)
				}
				select {
				case checked <- struct{}{}:
				default:
				}
				return admitted, err
			})
			start := func(ctx context.Context, session domain.SessionID) error {
				rec, _, err := h.Store.GetSession(ctx, session)
				if err != nil {
					return err
				}
				if _, err = h.Store.SetSessionHibernated(ctx, session, rec.Revision, nil); err != nil {
					return err
				}
				controller, err := p.chat.Start(ctx, chatsvc.StartConfig{SessionID: session, ProjectID: rec.ProjectID, Kind: rec.Kind, Harness: rec.Harness, WorkspacePath: h.dir, Model: rec.Metadata.Model, Effort: rec.Metadata.Effort})
				if err != nil || scenario != "settings" {
					return err
				}
				original := controller.Settings()
				changed := original
				changed.ReasoningEffort = "changed"
				if err := controller.SetSettings(ctx, changed); err != nil {
					return err
				}
				// Only the live controller snapshot differs at provider dispatch.
				conv, err := h.Store.ConversationForSession(ctx, session)
				if err != nil {
					return err
				}
				return h.Store.SetConversationSettings(ctx, conv.ID, original, h.now)
			}
			p.chat.SetWakeCallback(start)
			receipts := coordination.New(coordination.Deps{Store: h.Store, DrainWorkflowTurn: p.chat.DrainWorkflowTurn})
			msg := ports.ChatUserMessage{Text: "human", ClientMessageID: "human", Origin: domain.MessageOriginHuman}
			var human domain.ConversationTurn
			if scenario == "restart" || scenario == "lost wake" {
				human, err = p.chat.QueueUserMessage(h.ctx, id, msg)
				must(t, err)
				if scenario == "restart" {
					must(t, start(h.ctx, id))
				}
				must(t, receipts.Process(h.ctx, w.ID))
			} else {
				human, err = p.chat.Send(h.ctx, id, msg)
				must(t, err)
			}
			select {
			case <-checked:
			case <-time.After(3 * time.Second):
				t.Fatal("wake never reached the assignment gate")
			}
			// Wait for the initial drain to leave the controller's send lock.
			must(t, p.chat.WithPauseBoundary(h.ctx, id, func() error { return nil }))
			state := func(turn string) domain.TurnState {
				v, err := h.Store.TurnByID(h.ctx, turn)
				must(t, err)
				return v.State
			}
			if scenario == "provider error" {
				require.Equal(t, domain.TurnStateFailed, state(w.TargetTurnID))
				for range 2 {
					must(t, receipts.Process(h.ctx, w.ID))
				}
				require.Len(t, p.sends, 1)
				require.Contains(t, <-p.sends, "--assignment "+w.ID)
				return
			}
			if scenario == "settings" || scenario == "superseded" {
				require.Equal(t, domain.TurnStateCancelled, state(w.TargetTurnID))
				must(t, h.Store.WorkflowWrite(h.ctx, h.id.Root, func(q *gen.Queries) error {
					turn, err := q.SelectConversationTurnByID(h.ctx, w.TargetTurnID)
					require.False(t, turn.PromotionStartedAt.Valid)
					require.Empty(t, turn.ProviderInputText)
					return err
				}))
				require.Equal(t, domain.TurnStateRunning, state(human.ID))
				require.Len(t, p.sends, 1)
				require.Equal(t, "human", <-p.sends)
				return
			}
			require.Empty(t, p.sends)
			require.Equal(t, domain.TurnStateQueued, state(w.TargetTurnID))
			require.Equal(t, domain.TurnStateQueued, state(human.ID))
			must(t, receipts.Process(h.ctx, w.ID))
			require.Empty(t, p.sends)
			switch scenario {
			case "update gate", "lookup":
				conv, err := h.Store.ConversationForSession(h.ctx, id)
				must(t, err)
				pending, err := h.Store.WorkflowAgentDrainPending(h.ctx, conv.ID)
				must(t, err)
				require.True(t, pending, "workflow reservation stranded before provider input")
				head, err := h.Store.NextQueuedTurn(h.ctx, conv.ID)
				must(t, err)
				require.Equal(t, w.TargetTurnID, head.TurnID)
				if scenario == "update gate" {
					p.chat.DispatchGate.Resume()
				} else {
					db.failLookup.Store(false)
				}
			case "interrupted":
				leadTurn("resume", domain.TurnStateCompleted)
			default:
				pause.State, pause.UpdatedAt = "cancelled", h.now
				must(t, h.Store.TransitionCooperativePause(h.ctx, pause, "requested"))
				must(t, h.Store.PublishCooperativePause(h.ctx, pause.ID, pause.State))
			}
			for range 2 {
				must(t, receipts.Process(h.ctx, w.ID))
			}
			require.Len(t, p.sends, 1)
			sent := <-p.sends
			require.Contains(t, sent, "--assignment "+w.ID)
			require.Equal(t, domain.TurnStateRunning, state(w.TargetTurnID))
			require.Equal(t, domain.TurnStateQueued, state(human.ID))
			// Holding the lead after provider admission still permits the
			// accepted assignment to submit and complete normally.
			_, err = h.Store.ReserveCooperativePause(h.ctx, domain.CooperativePause{ID: "later", TargetSessionID: h.id.Root, CallerSessionID: id, Checkpoint: "after send", Reason: "wait", CreatedAt: h.now})
			must(t, err)
			result := `{"content":"draft"}`
			_, err = h.AgentIO(h.agentScope(h.ctx, id), id, w.ID, &result)
			must(t, err)
			p.events <- ports.ChatEvent{Kind: ports.ChatEventTurnCompleted, ProviderTurnID: sent, TurnState: domain.TurnStateCompleted}
			select {
			case text := <-p.sends:
				require.Equal(t, "human", text)
			case <-time.After(3 * time.Second):
				t.Fatal("human message did not drain")
			}
			must(t, receipts.Process(h.ctx, w.ID))
			require.Equal(t, "completed", h.delivery(claim).Outcome)
		})
	}
}

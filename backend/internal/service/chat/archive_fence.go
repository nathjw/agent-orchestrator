package chat

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

func (s *Service) archiveQueueGate(id domain.SessionID) *sync.RWMutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.archiveQueueGates == nil {
		s.archiveQueueGates = make(map[domain.SessionID]*sync.RWMutex)
	}
	gate := s.archiveQueueGates[id]
	if gate == nil {
		gate = &sync.RWMutex{}
		s.archiveQueueGates[id] = gate
	}
	return gate
}

func (s *Service) archiveIntakeFenced(id domain.SessionID) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.archiveFences[id]
}

// FenceIdleChat reversibly closes intake and queue dispatch without interrupting
// or settling any accepted work. The caller holds its session operation fence
// and must retain this release through teardown. StopChat can still take the
// controller gate: the persistent fences, rather than that mutex, close intake.
func (s *Service) FenceIdleChat(ctx context.Context, id domain.SessionID) (func(), error) {
	return s.fenceTaskChat(ctx, id, true)
}

// FenceTaskStop closes new intake and dispatch while preserving the active
// turn for the owning stop operation to cancel. It has no provider effects.
func (s *Service) FenceTaskStop(ctx context.Context, id domain.SessionID) (func(), error) {
	return s.fenceTaskChat(ctx, id, false)
}

func (s *Service) fenceTaskChat(ctx context.Context, id domain.SessionID, idleOnly bool) (func(), error) {
	gate := s.controllerGate(domain.SessionConversationOwner(id))
	if err := gate.lock(ctx); err != nil {
		return nil, err
	}
	defer gate.unlock()
	queueGate := s.archiveQueueGate(id)
	if !queueGate.TryLock() {
		return nil, ErrTurnRunning
	}
	s.mu.Lock()
	if s.archiveFences[id] {
		s.mu.Unlock()
		queueGate.Unlock()
		return nil, ErrControllerHandoff
	}
	if s.archiveFences == nil {
		s.archiveFences = make(map[domain.SessionID]bool)
	}
	s.archiveFences[id] = true
	s.mu.Unlock()
	var fenced *Controller
	release := sync.OnceFunc(func() {
		if fenced != nil && fenced.State() != ports.ChatControllerStopped {
			fenced.AbortHandoff()
		}
		s.mu.Lock()
		delete(s.archiveFences, id)
		s.mu.Unlock()
		queueGate.Unlock()
	})
	fail := func(err error) (func(), error) { release(); return nil, err }
	if idleOnly {
		if err := s.requireQuiescentSides(ctx, id); err != nil {
			return fail(err)
		}
	}
	controller, err := s.Controller(id)
	if err == nil && controller.State() != ports.ChatControllerStopped {
		if !idleOnly {
			controller.sendMu.Lock()
			controller.mu.Lock()
			busy := controller.handoff != controllerHandoffNone || controller.operations != 0
			if !busy {
				controller.handoff = controllerHandoffArchive
				fenced = controller
			}
			controller.mu.Unlock()
			controller.sendMu.Unlock()
			if busy {
				return fail(ErrControllerHandoff)
			}
			return release, nil
		}
		controller.sendMu.Lock()
		controller.mu.Lock()
		busy := controller.state != ports.ChatControllerReady || controller.handoff != controllerHandoffNone ||
			controller.pendingTurnID != "" || controller.dispatchingTurnID != "" ||
			controller.compactionPending || controller.operations != 0
		if !busy {
			controller.handoff = controllerHandoffArchive
			fenced = controller
		}
		controller.mu.Unlock()
		if busy {
			controller.sendMu.Unlock()
			return fail(ErrTurnRunning)
		}
		pending, readErr := s.conversationWorkPending(ctx, controller.conversation.ID)
		controller.sendMu.Unlock()
		if readErr != nil {
			return fail(readErr)
		}
		if pending {
			return fail(ErrTurnRunning)
		}
		// A settled turn can leave native background commands alive. Keep the
		// intake/dispatch and controller replacement fences through inventory;
		// release sendMu so provider events can still be projected during I/O.
		hibernator, ok := controller.conv.(ports.ChatProviderHibernator)
		if !ok {
			return fail(fmt.Errorf("%w: archive provider cannot check background work", ports.ErrChatRecoveryInconclusive))
		}
		ready, err := hibernator.CanHibernate(ctx)
		if err != nil {
			return fail(fmt.Errorf("check archive provider background work: %w", err))
		}
		if err := ctx.Err(); err != nil {
			return fail(err)
		}
		if !ready {
			return fail(ports.ErrChatRecoveryInconclusive)
		}
		// Provider events may have changed state while inventory was in flight.
		// An affirmative inventory cannot override newly observed work.
		controller.sendMu.Lock()
		controller.mu.Lock()
		busy = controller.state != ports.ChatControllerReady || controller.handoff != controllerHandoffArchive ||
			controller.pendingTurnID != "" || controller.dispatchingTurnID != "" ||
			controller.compactionPending || controller.operations != 0
		controller.mu.Unlock()
		pending, readErr = s.conversationWorkPending(ctx, controller.conversation.ID)
		controller.sendMu.Unlock()
		if readErr != nil {
			return fail(readErr)
		}
		if busy || pending {
			return fail(ErrTurnRunning)
		}
		return release, nil
	}
	if err != nil && !errors.Is(err, ErrNoController) {
		return fail(err)
	}
	if !idleOnly {
		return release, nil
	}
	// Verification is a read operation, including for stopped read-only task
	// agents. Input admission still uses requireChatSession and remains closed.
	rec, found, err := s.sessions.GetSession(ctx, id)
	if err != nil {
		return fail(err)
	}
	if !found {
		return fail(ports.ErrSessionNotFound)
	}
	if domain.NormalizeSessionMode(rec.Mode) != domain.SessionModeChat {
		return fail(ErrNotChatMode)
	}
	// ActivityExited also describes a lost attachment to a surviving provider.
	// HibernatedAt is a shutdown intent, written before provider shutdown. Neither
	// proves quiescence without live inventory. A read-only child is different:
	// ManageTaskAgent clears stop-pending only after confirmed shutdown, and its
	// lock/archive state prevents another provider from starting afterward.
	confirmedStoppedChild := rec.TaskParentID != "" && (rec.TaskAgentLocked || rec.TaskAgentArchived) &&
		!rec.TaskAgentStopPending && rec.Activity.State == domain.ActivityExited
	if !confirmedStoppedChild {
		return fail(fmt.Errorf("%w: detached Chat provider has no confirmed shutdown", ports.ErrChatRecoveryInconclusive))
	}
	conversation, err := s.store.ConversationForSession(ctx, id)
	if errors.Is(err, domain.ErrNoConversation) {
		return release, nil
	}
	if err != nil {
		return fail(err)
	}
	if pending, err := s.conversationWorkPending(ctx, conversation.ID); err != nil {
		return fail(err)
	} else if pending {
		return fail(ErrTurnRunning)
	}
	return release, nil
}

// Completion's intake fence is held while inspecting side work and provider
// background commands. Shutdown later records the conclusive stop separately.
func (s *Service) requireQuiescentSides(ctx context.Context, id domain.SessionID) error {
	if s.sides == nil || s.sides.launchID() == "" {
		return nil
	}
	sides, err := s.sides.store.ListSideConversations(ctx, id, s.sides.launchID())
	if err != nil {
		return err
	}
	for _, side := range sides {
		if side.State == "closed" {
			continue
		}
		if side.State == "opening" || side.State == "recovering" {
			return ErrTurnRunning
		}
		turns, _, err := s.sides.store.SideTurns(ctx, side.ID, time.Time{}, 0)
		if err != nil {
			return err
		}
		for _, turn := range turns {
			if turn.State == "queued" || turn.State == "running" {
				return ErrTurnRunning
			}
		}
		s.sides.mu.Lock()
		runtime := s.sides.runtimes[side.ID]
		s.sides.mu.Unlock()
		if runtime == nil {
			return ports.ErrChatRecoveryInconclusive
		}
		runtime.mu.Lock()
		busy := runtime.activeTurnID != "" || runtime.compacting
		runtime.mu.Unlock()
		if busy {
			return ErrTurnRunning
		}
		probe, ok := runtime.conv.(ports.ChatProviderHibernator)
		if !ok {
			return ports.ErrChatRecoveryInconclusive
		}
		quiet, err := probe.CanHibernate(ctx)
		if err != nil {
			return err
		}
		if !quiet {
			return ErrTurnRunning
		}
	}
	return nil
}

func (s *Service) beginSideMutation(ctx context.Context, id domain.SessionID) (func(), error) {
	gate := s.archiveQueueGate(id)
	if !gate.TryRLock() {
		return nil, ErrControllerHandoff
	}
	if _, err := s.requireChatSession(ctx, id); err != nil {
		gate.RUnlock()
		return nil, err
	}
	return gate.RUnlock, nil
}

package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
)

type stableAfterStopAgent struct {
	transitionAgent
	runtime *transitionRuntime
	calls   atomic.Int64
}

func (a *stableAfterStopAgent) NativeConversationID(ctx context.Context, session ports.SessionRef, mode domain.SessionMode, id string) (string, bool, error) {
	if a.calls.Add(1) > 1 && a.runtime.destroyed == 0 {
		return "", false, errors.New("native history is busy while CLI is alive")
	}
	return a.transitionAgent.NativeConversationID(ctx, session, mode, id)
}
func TestLocalTerminalStopsBeforeHistoryStabilityProbe(t *testing.T) {
	manager, store, runtime, chat, _ := newTransitionManager(t, domain.SessionModeTUI)
	useFastInterfaceTransitionTimings(manager)
	agent := &stableAfterStopAgent{runtime: runtime}
	manager.agents = singleAgent{agent: agent}
	transition, err := manager.StartInterfaceTransition(t.Context(), "session-1", domain.SessionModeChat, domain.SessionInterfaceTransitionDrain, domain.SessionInterfaceTransitionHistoryStrict)
	if err != nil {
		t.Fatal(err)
	}
	settled := awaitTransition(t, store, transition.ID)
	if settled.Phase != domain.SessionInterfaceTransitionCompleted {
		t.Fatalf("transition=%+v", settled)
	}
	if runtime.destroyed != 1 || agent.calls.Load() < 2 || chat.start.ProviderConversationID != "native-1" {
		t.Fatalf("stops=%d probes=%d native=%s", runtime.destroyed, agent.calls.Load(), chat.start.ProviderConversationID)
	}
}
func TestLocalStopFirstRestoresTerminalWhenChatStartFails(t *testing.T) {
	manager, store, runtime, chat, _ := newTransitionManager(t, domain.SessionModeTUI)
	useFastInterfaceTransitionTimings(manager)
	chat.startErr = errors.New("provider failed to resume")
	transition, err := manager.StartInterfaceTransition(t.Context(), "session-1", domain.SessionModeChat, domain.SessionInterfaceTransitionDrain, domain.SessionInterfaceTransitionHistoryStrict)
	if err != nil {
		t.Fatal(err)
	}
	settled := awaitTransition(t, store, transition.ID)
	if settled.Phase != domain.SessionInterfaceTransitionFailed || settled.ErrorCode != "TARGET_RESUME_FAILED" {
		t.Fatalf("transition=%+v", settled)
	}
	if store.sessions["session-1"].Mode != domain.SessionModeTUI || runtime.created != 1 {
		t.Fatalf("terminal not restored; created=%d", runtime.created)
	}
}

// Switching a resumable terminal to Chat relies on a conclusive stop and native
// history, not on interpreting the terminal's last visible screen.
func TestTerminalToChatStopsAcrossSurfaceStates(t *testing.T) {
	for _, tc := range []struct {
		name      string
		state     domain.ActivityState
		agent     ports.Agent
		output    string
		styledErr error
	}{
		{name: "stale idle", state: domain.ActivityIdle, agent: transitionSurfaceAgent{}, output: idleTerminalOutput},
		{name: "active work", state: domain.ActivityActive, agent: transitionSurfaceAgent{}, output: activeTerminalOutput},
		{name: "visible decision", state: domain.ActivityIdle, agent: transitionSurfaceAgent{}, output: decisionTerminalOutput},
		{name: "ambiguous surface", state: domain.ActivityIdle, agent: transitionDetectorAgent{}, output: ambiguousTerminalOutput},
		{name: "no detector", state: domain.ActivityIdle, agent: transitionAgent{}},
		{name: "styled output unavailable", state: domain.ActivityIdle, agent: transitionSurfaceAgent{}, styledErr: errors.New("styled output unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, store, runtime, chat, log := newTransitionManager(t, domain.SessionModeTUI)
			useFastInterfaceTransitionTimings(manager)
			manager.agents = singleAgent{agent: tc.agent}
			rec := store.sessions["session-1"]
			rec.Activity = domain.Activity{State: tc.state, LastActivityAt: time.Now().Add(-time.Hour)}
			store.sessions[rec.ID] = rec
			runtime.aliveByHandle = map[string]bool{"runtime-1": true}
			runtime.outputs = []string{tc.output}
			runtime.styledOutputErr = tc.styledErr
			gate := &transitionInputGate{acquired: make(chan string, 1), released: make(chan string, 1)}
			manager.SetTerminalInputGate(gate)
			transition, err := manager.StartInterfaceTransition(t.Context(), rec.ID, domain.SessionModeChat, domain.SessionInterfaceTransitionDrain, domain.SessionInterfaceTransitionHistoryStrict)
			if err != nil {
				t.Fatal(err)
			}
			settled := awaitTransition(t, store, transition.ID)
			if settled.Phase != domain.SessionInterfaceTransitionCompleted || chat.start.ProviderConversationID != "native-1" {
				t.Fatalf("transition=%+v native=%q", settled, chat.start.ProviderConversationID)
			}
			if got := fmt.Sprint(*log); got != "[interrupt:tui:runtime-1 stop:tui:runtime-1 start:chat]" {
				t.Fatalf("controller order = %s", got)
			}
			if runtime.outputCalls != 0 || runtime.styledOutputCalls != 0 {
				t.Fatalf("known native history should not require surface proof: output=%d styled=%d", runtime.outputCalls, runtime.styledOutputCalls)
			}
			select {
			case <-gate.released:
			case <-time.After(time.Second):
				t.Fatal("terminal input gate remained closed")
			}
		})
	}
}

func TestTerminalDrainRequiresQuiescenceAndPreservesController(t *testing.T) {
	for _, tc := range []struct {
		name      string
		state     domain.ActivityState
		agent     ports.Agent
		output    string
		styledErr error
		wantErr   error
	}{
		{name: "idle surface", state: domain.ActivityIdle, agent: transitionSurfaceAgent{}, output: idleTerminalOutput},
		{name: "visible decision", state: domain.ActivityIdle, agent: transitionSurfaceAgent{}, output: decisionTerminalOutput, wantErr: errDrainDecisionPending},
		{name: "ambiguous surface", state: domain.ActivityIdle, agent: transitionSurfaceAgent{}, output: ambiguousTerminalOutput, wantErr: errDrainQuiescenceUnverified},
		{name: "no detector", state: domain.ActivityIdle, agent: transitionAgent{}, wantErr: errDrainQuiescenceUnverified},
		{name: "legacy detector", state: domain.ActivityIdle, agent: transitionDetectorAgent{}, output: idleTerminalOutput},
		{name: "recovered unstyled host", state: domain.ActivityIdle, agent: transitionSurfaceDetectorAgent{}, output: idleTerminalOutput, styledErr: ports.ErrStyledTerminalOutputUnavailable},
		{name: "active work waits for cancellation", state: domain.ActivityActive, agent: transitionSurfaceAgent{}, output: activeTerminalOutput, wantErr: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manager, store, runtime, _, log := newTransitionManager(t, domain.SessionModeTUI)
			useFastInterfaceTransitionTimings(manager)
			manager.agents = singleAgent{agent: tc.agent}
			now := time.Now()
			rec := store.sessions["session-1"]
			rec.Activity = domain.Activity{State: tc.state, LastActivityAt: now.Add(-time.Minute)}
			store.sessions[rec.ID] = rec
			runtime.aliveByHandle = map[string]bool{"runtime-1": true}
			runtime.outputs = []string{tc.output}
			runtime.styledOutputErr = tc.styledErr
			ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
			defer cancel()
			err := manager.prepareSourceHandoff(ctx, rec, domain.SessionInterfaceTransitionDrain, now)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("drain error = %v, want %v", err, tc.wantErr)
			}
			if runtime.destroyed != 0 || runtime.created != 0 || len(*log) != 0 {
				t.Fatalf("drain changed controllers: %v", *log)
			}
		})
	}
}

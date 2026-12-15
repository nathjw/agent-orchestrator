package chat

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/stretchr/testify/require"
)

type idleProvider struct {
	ports.ChatConversation
	check func(context.Context) (bool, error)
}

func (p idleProvider) CanHibernate(ctx context.Context) (bool, error) { return p.check(ctx) }
func (idleProvider) Hibernate() error                                 { panic("inspection must not hibernate") }

type idleSides struct{ SideStore }

func (idleSides) ListOpenSidesForRun(context.Context, string) ([]domain.SideConversation, error) {
	return []domain.SideConversation{{SessionID: "worker", ID: "side", SourceProviderID: "private", SelectedText: "private", Harness: domain.HarnessDeepSeek}}, nil
}

func TestUpdateIdleDiagnosesLiveControllers(t *testing.T) {
	owner := domain.SessionConversationOwner("worker")
	c := &Controller{sessionID: "worker", state: ports.ChatControllerReady}
	s := &Service{ownerControllers: map[domain.ConversationOwner]*Controller{owner: c}}
	inspect := func() []domain.UpdateBlocker {
		var found domain.UpdateFindings
		s.UpdateIdle(t.Context(), nil, found.Add)
		return found.Rows
	}
	check := func(state string) {
		t.Helper()
		rows := inspect()
		require.Len(t, rows, 1)
		require.Equal(t, state, rows[0].Probe)
		require.Equal(t, "worker", rows[0].SessionID)
		require.Positive(t, rows[0].EvaluatedAt)
		require.NotContains(t, fmt.Sprint(rows), "private")
	}
	for _, h := range []domain.AgentHarness{domain.HarnessDeepSeek, domain.HarnessOpenCodeV2} {
		c.harness = h
		c.conv = idleProvider{check: func(context.Context) (bool, error) { return false, ports.ErrIdleCheckUnsupported }}
		check("unsupported")
		require.Equal(t, string(h), inspect()[0].Harness)
	}
	c.conv = nil
	check("unsupported")
	c.state = ports.ChatControllerConnecting
	check("not-ready")
	c.state = ports.ChatControllerReady
	c.pendingTurnID = "turn"
	check("in-flight")
	c.pendingTurnID = ""
	c.conv = idleProvider{check: func(context.Context) (bool, error) { return false, nil }}
	check("busy")
	c.conv = idleProvider{check: func(context.Context) (bool, error) { return false, errors.New("private") }}
	check("probe-error")
	c.conv = idleProvider{check: func(context.Context) (bool, error) { return false, context.DeadlineExceeded }}
	check("timeout")
	c.conv = idleProvider{check: func(context.Context) (bool, error) { return true, nil }}
	require.Empty(t, inspect())
	s.sides = &sideManager{store: idleSides{}}
	check("open")
	s.sides = nil
	c.conv = idleProvider{check: func(context.Context) (bool, error) {
		s.mu.Lock()
		delete(s.ownerControllers, owner)
		s.mu.Unlock()
		return true, nil
	}}
	rows := inspect()
	require.Len(t, rows, 1)
	require.Equal(t, "inventory-changed", rows[0].Probe)
}

func TestUpdateIdleTimeoutHoldsOperation(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	c := &Controller{state: ports.ChatControllerReady, conv: idleProvider{check: func(context.Context) (bool, error) {
		<-release
		return true, nil
	}}}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	require.Equal(t, "timeout", c.updateIdle(ctx))
	require.Equal(t, "in-flight", c.updateIdle(t.Context()))
}

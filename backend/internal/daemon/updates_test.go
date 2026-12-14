package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/aoagents/agent-orchestrator/backend/internal/domain"
	"github.com/aoagents/agent-orchestrator/backend/internal/ports"
	"github.com/stretchr/testify/require"
)

type updateProbe struct {
	reason     string
	alive, job bool
	err        error
}

func (p *updateProbe) DaemonUpdateBlocker(context.Context) (string, error) { return p.reason, nil }
func (p *updateProbe) DaemonUpdateTerminals(context.Context) ([]string, error) {
	return []string{"tty"}, nil
}
func (p *updateProbe) DaemonUpdateChatOwners(context.Context) ([]domain.SessionID, error) {
	return nil, nil
}
func (p *updateProbe) IsChildAlive(context.Context, ports.RuntimeHandle) (bool, error) {
	return p.alive, p.err
}
func (p *updateProbe) ActiveJobs() bool                                    { return p.job }
func (p *updateProbe) UpdateIdle(context.Context, []domain.SessionID) bool { return true }

func TestDaemonUpdateFailClosed(t *testing.T) {
	p := &updateProbe{}
	a := updateActivity{store: p, chat: p, jobs: p, runtime: p}
	check := func(want string) { t.Helper(); require.Equal(t, want, a.blocker(t.Context())) }
	check("Startup reconciliation incomplete")
	a.reconciled.Store(true)
	p.reason = "Review in progress"
	check(p.reason)
	p.reason = ""
	p.job = true
	check("Install job in progress")
	p.job = false
	p.err = errors.New("transport lost")
	check("Terminal activity unknown")
	p.err = nil
	p.alive = true
	check("Live terminal or command")
	p.alive = false
	check("")
}
